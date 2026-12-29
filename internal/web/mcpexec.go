package web

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// An exec tool waits defaultExecWait seconds for its command when the call names no wait, and at most maxExecWait.
const (
	defaultExecWait = 60
	maxExecWait     = 300
)

type execArgs struct {
	Name        string `json:"name" jsonschema:"the Box's name"`
	Command     string `json:"command" jsonschema:"the command, which bash runs in the Box's work tree"`
	WaitSeconds *int   `json:"wait_seconds,omitempty" jsonschema:"how many seconds to wait for it to end, 0 to 300; 60 when not given"`
}

type execWaitArgs struct {
	Name        string `json:"name" jsonschema:"the Box's name"`
	Exec        int    `json:"exec" jsonschema:"the exec's id, as box_exec gave it"`
	WaitSeconds *int   `json:"wait_seconds,omitempty" jsonschema:"how many seconds to wait for it to end, 0 to 300; 60 when not given"`
	AfterBytes  int64  `json:"after_bytes,omitempty" jsonschema:"how many bytes of its output the last answer showed, as it said; only later output is shown"`
}

type execKillArgs struct {
	Name string `json:"name" jsonschema:"the Box's name"`
	Exec int    `json:"exec" jsonschema:"the exec's id, as box_exec gave it"`
}

func (t taskScope) addExec(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_exec", Description: "Run a command in one of this task's running Boxes and wait up to wait_seconds for it to end. " +
		"A command still running then runs on: the answer gives its exec id for box_exec_wait and box_exec_kill."},
		func(ctx context.Context, req *mcp.CallToolRequest, in execArgs) (*mcp.CallToolResult, any, error) {
			name, wait, why, err := s.execCall(ctx, t.task, in.Name, in.WaitSeconds)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			began := time.Now()
			var started wire.BoxExecStarted
			if why, err := s.execOp(ctx, t.task, name, execAsk{Op: "start", Command: in.Command}, &started, "the command may have started, and no exec id came back\n"); why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			got, why, err := s.waitExec(ctx, req, t.task, name, execAsk{Op: "wait", N: started.N, Seconds: wait}, "")
			if why != "" || err != nil {
				return toolRefusal(fmt.Sprintf("%sexec %d started in Box %s; box_exec_wait it\n", why, started.N, name)), nil, err
			}
			return toolText(execText(name, got, 0, time.Since(began))), nil, nil
		})
}

func (t taskScope) addExecWait(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_exec_wait", Description: "Wait again up to wait_seconds for an exec box_exec started to end, " +
		"and show its output past after_bytes."},
		func(ctx context.Context, req *mcp.CallToolRequest, in execWaitArgs) (*mcp.CallToolResult, any, error) {
			name, wait, why, err := s.execCall(ctx, t.task, in.Name, in.WaitSeconds)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			began := time.Now()
			again := fmt.Sprintf(`box_exec_wait {"name":%q,"exec":%d,"after_bytes":%d} again`+"\n", name, in.Exec, in.AfterBytes)
			got, why, err := s.waitExec(ctx, req, t.task, name, execAsk{Op: "wait", N: in.Exec, Seconds: wait}, again)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			got.Bytes = max(got.Bytes, in.AfterBytes)
			return toolText(execText(name, got, in.AfterBytes, time.Since(began))), nil, nil
		})
}

func (t taskScope) addExecKill(s *server, m *mcp.Server) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_exec_kill", Description: "Stop an exec box_exec started, with every process it started, and show how it ended."},
		func(ctx context.Context, req *mcp.CallToolRequest, in execKillArgs) (*mcp.CallToolResult, any, error) {
			name, _, why, err := s.execCall(ctx, t.task, in.Name, nil)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			began := time.Now()
			again := fmt.Sprintf(`box_exec_kill {"name":%q,"exec":%d} again`+"\n", name, in.Exec)
			got, why, err := s.waitExec(ctx, req, t.task, name, execAsk{Op: "kill", N: in.Exec}, again)
			switch {
			case why != "" || err != nil:
				return toolRefusal(why), nil, err
			case !got.Ended && !got.Gone:
				// A runner before Gone answers a kill that left no exit code like this, and cannot say why.
				return toolText(outputText(got, 0) + fmt.Sprintf("no exit code was recorded for exec %d\n", got.N)), nil, nil
			}
			return toolText(execText(name, got, 0, time.Since(began))), nil, nil
		})
}

// notRunning is why an exec tool refuses a Box that does not run, by its state.
var notRunning = map[domain.BoxState]string{
	domain.BoxStopped: "Box %s is stopped; box_start it\n",
	domain.BoxAsleep:  "Box %s is asleep; box_start wakes it as it was\n",
}

// execCall reads an exec tool's Box and wait, and why the call is refused: its task does not run, the wait is out of
// bounds, or the task never made the Box or stopped it.
func (s *server) execCall(ctx context.Context, id domain.TaskID, raw string, wait *int) (domain.BoxName, int, string, error) {
	name, why, err := s.liveBox(ctx, id, raw)
	if why != "" || err != nil {
		return "", 0, why, err
	}
	if wait != nil && (*wait < 0 || *wait > maxExecWait) {
		return "", 0, fmt.Sprintf("wait_seconds is 0 to %d, not %d\n", maxExecWait, *wait), nil
	}
	box, why, err := s.madeBox(ctx, id, name)
	if why != "" || err != nil {
		return "", 0, why, err
	}
	if why, ok := notRunning[box.State]; ok {
		return "", 0, fmt.Sprintf(why, name), nil
	}
	if wait == nil {
		return name, defaultExecWait, "", nil
	}
	return name, *wait, "", nil
}

// waitExec runs a wait or kill where the task's link is, telling a desk that asked for progress that it still waits.
// A wait this replica stops during answers as one whose time ran out with the exec running.
func (s *server) waitExec(ctx context.Context, req *mcp.CallToolRequest, id domain.TaskID, name domain.BoxName, a execAsk, again string) (wire.BoxExecResult, string, error) {
	var got wire.BoxExecResult
	var why string
	var err error
	waited, stop := s.untilStopping(ctx)
	defer stop()
	tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), fmt.Sprintf("exec %d in Box %s running", a.N, name), func() {
		why, err = s.execOp(waited, id, name, a, &got, again)
	})
	switch {
	case (why == "" && err == nil) || waited.Err() == nil || ctx.Err() != nil:
		return got, why, err
	case a.Op == "kill":
		return got, "this portal replica stopped before the kill ended\n" + again, nil
	}
	e := domain.Exec{Box: name, N: a.N}
	return wire.BoxExecResult{BoxExecStarted: wire.BoxExecStarted{N: e.N, Log: e.Log(), RC: e.RC()}}, "", nil
}

// execOp asks the replica that holds the task's link to run a, and reads its answer into out. An ask cut short ends
// with again, what the agent calls next.
func (s *server) execOp(ctx context.Context, id domain.TaskID, name domain.BoxName, a execAsk, out any, again string) (string, error) {
	ask, err := json.Marshal(a)
	if err != nil {
		return "", fmt.Errorf("write the exec ask: %w", err)
	}
	body, why, cut := s.atLink(ctx, id, boxAsk{method: http.MethodPost, name: name, sub: "/exec", body: ask, here: s.execOpHere})
	if why != "" {
		return cutLine(strings.TrimSuffix(why, "\n")+"\n", cut, again), nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return "", fmt.Errorf("read the exec's answer: %w", err)
	}
	return "", nil
}

// execText is how an exec stands as the agent reads it: its output past byte after, then how it ended, that it was lost,
// or how to go on with it.
func execText(name domain.BoxName, got wire.BoxExecResult, after int64, took time.Duration) string {
	text := outputText(got, after)
	secs := int(took.Seconds())
	switch {
	case got.Ended && got.Memory > 0:
		return text + fmt.Sprintf("exit %d after %ds: stopped for memory, as commands in this Box may use %s. The Box and its Docker still run.\n",
			got.ExitCode, secs, domain.Size(got.Memory))
	case got.Ended:
		return text + fmt.Sprintf("exit %d after %ds\n", got.ExitCode, secs)
	case got.Gone:
		return text + fmt.Sprintf("lost when the Box restarted: exec %d has no exit code. Run it again with box_exec.\n", got.N)
	}
	return text + fmt.Sprintf("still running after %ds, exec %d, log %s\n", secs, got.N, got.Log) +
		fmt.Sprintf(`box_exec_wait {"name":%q,"exec":%d,"after_bytes":%d} shows what comes next; box_exec_kill {"name":%q,"exec":%d} stops it`+"\n",
			name, got.N, got.Bytes, name, got.N)
}

// outputText is the output got carries past byte after, and how many bytes between its head and tail it left out.
func outputText(got wire.BoxExecResult, after int64) string {
	head := clip(got.Head, after)
	if got.Tail == "" {
		return lined(head)
	}
	tailAt := got.Bytes - int64(len(got.Tail))
	tail := clip(got.Tail, after-tailAt)
	if gap := tailAt - max(after, int64(len(got.Head))); gap > 0 {
		return lined(head) + fmt.Sprintf("[%d bytes left out, the whole output is in %s]\n", gap, got.Log) + lined(tail)
	}
	return lined(head + tail)
}

func clip(s string, from int64) string {
	switch {
	case from <= 0:
		return s
	case from >= int64(len(s)):
		return ""
	}
	return strings.ToValidUTF8(s[from:], "")
}

func lined(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}
