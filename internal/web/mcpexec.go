package web

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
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
	Again       string `json:"again,omitempty" jsonschema:"the token a cut box_exec gave, to find the command it started, or start it if it never did"`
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

// execTarget is the Box an exec tool's call reaches: the id its link is held under, the Box's name there, the name the
// caller used for it, the seconds to wait, and what notes the call as use of the Box.
type execTarget struct {
	id   domain.TaskID
	box  domain.BoxName
	as   string
	wait int
	used func()
	// by is who runs commands through the call, and kept is closed once the command it started is recorded, nil for none.
	by   commandBy
	kept <-chan struct{}
}

// execResolver reads an exec tool's name and wait into the Box it reaches, or why the call is refused. op is start, wait
// or kill.
type execResolver func(ctx context.Context, raw string, wait *int, op string) (execTarget, string, error)

// execDescriptions are what the three exec tools tell the agent that reads them, for exec, wait and kill.
type execDescriptions [3]string

func (t taskScope) execTarget(s *server) execResolver {
	return func(ctx context.Context, raw string, wait *int, _ string) (execTarget, string, error) {
		name, secs, why, err := s.execCall(ctx, t.task, raw, wait)
		if why != "" || err != nil {
			return execTarget{}, why, err
		}
		return execTarget{id: t.task, box: name, as: string(name), wait: secs, used: func() {}, by: commandBy{task: t.task}}, "", nil
	}
}

func (s *server) addExecTools(m *mcp.Server, resolve execResolver, desc execDescriptions) {
	s.addExec(m, resolve, desc[0])
	s.addExecWait(m, resolve, desc[1])
	s.addExecKill(m, resolve, desc[2])
}

func (s *server) addExec(m *mcp.Server, resolve execResolver, desc string) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_exec", Description: desc},
		func(ctx context.Context, req *mcp.CallToolRequest, in execArgs) (*mcp.CallToolResult, any, error) {
			tg, why, err := resolve(ctx, in.Name, in.WaitSeconds, "start")
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			if in.Again != "" && !domain.IsExecToken(in.Again) {
				return toolRefusal("again is the token a cut box_exec gave, or left out\n"), nil, nil
			}
			began := time.Now()
			var started wire.BoxExecStarted
			tg.used()
			tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), "the command in Box "+tg.as+" starting", func() {
				started, tg.wait, why, err = s.startOnce(ctx, tg, in)
			})
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			tg.kept = s.commandStarted(ctx, req, tg, started.N, in.Command, began)
			got, why, err := s.waitExec(ctx, req, tg, execAsk{Op: "wait", N: started.N, Seconds: tg.wait}, "")
			if why != "" || err != nil {
				return toolRefusal(fmt.Sprintf("%sexec %d started in Box %s; box_exec_wait it\n", why, started.N, tg.as)), nil, err
			}
			return toolText(execText(tg.as, got, 0, time.Since(began))), nil, nil
		})
}

// startOnce starts the command of in under one token, and when the start is cut asks again with that token for as long
// as the call may still wait, so a command that did start is found and not run twice. It gives the seconds left to wait.
func (s *server) startOnce(ctx context.Context, tg execTarget, in execArgs) (wire.BoxExecStarted, int, string, error) {
	var started wire.BoxExecStarted
	began := time.Now()
	a := execAsk{Op: "start", Command: in.Command, Token: in.Again}
	if in.Again == "" {
		var token [16]byte
		_, _ = rand.Read(token[:])
		a.Token = hex.EncodeToString(token[:])
	} else {
		a.Op = "repeat"
	}
	again := maybeStarted + fmt.Sprintf("box_exec with the same name and command and \"again\":%q finds it, or starts it if it never started\n", a.Token)
	why, cut, err := s.execAnswer(ctx, tg.id, tg.box, a, &started, again)
	if !cut || err != nil || a.Op == "repeat" {
		return started, tg.wait, why, err
	}
	until := began.Add(time.Duration(tg.wait) * time.Second)
	if time.Until(until) <= 0 {
		return started, 0, why, nil
	}
	a.Op = "repeat"
	repeat, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	why, cut, err = s.execAnswer(repeat, tg.id, tg.box, a, &started, again)
	if why != "" && !cut && !strings.HasSuffix(why, maybeStarted) {
		why += again
	}
	return started, max(0, int(time.Until(until)/time.Second)), why, err
}

func (s *server) addExecWait(m *mcp.Server, resolve execResolver, desc string) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_exec_wait", Description: desc},
		func(ctx context.Context, req *mcp.CallToolRequest, in execWaitArgs) (*mcp.CallToolResult, any, error) {
			tg, why, err := resolve(ctx, in.Name, in.WaitSeconds, "wait")
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			began := time.Now()
			again := fmt.Sprintf(`box_exec_wait {"name":%q,"exec":%d,"after_bytes":%d} again`+"\n", tg.as, in.Exec, in.AfterBytes)
			got, why, err := s.waitExec(ctx, req, tg, execAsk{Op: "wait", N: in.Exec, Seconds: tg.wait}, again)
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			got.Bytes = max(got.Bytes, in.AfterBytes)
			return toolText(execText(tg.as, got, in.AfterBytes, time.Since(began))), nil, nil
		})
}

func (s *server) addExecKill(m *mcp.Server, resolve execResolver, desc string) {
	mcp.AddTool(m, &mcp.Tool{Name: "box_exec_kill", Description: desc},
		func(ctx context.Context, req *mcp.CallToolRequest, in execKillArgs) (*mcp.CallToolResult, any, error) {
			tg, why, err := resolve(ctx, in.Name, nil, "kill")
			if why != "" || err != nil {
				return toolRefusal(why), nil, err
			}
			began := time.Now()
			again := fmt.Sprintf(`box_exec_kill {"name":%q,"exec":%d} again`+"\n", tg.as, in.Exec)
			got, why, err := s.waitExec(ctx, req, tg, execAsk{Op: "kill", N: in.Exec}, again)
			switch {
			case why != "" || err != nil:
				return toolRefusal(why), nil, err
			case !got.Ended && !got.Gone:
				// A runner before Gone answers a kill that left no exit code like this, and cannot say why.
				return toolText(outputText(got, 0) + fmt.Sprintf("no exit code was recorded for exec %d\n", got.N)), nil, nil
			}
			return toolText(execText(tg.as, got, 0, time.Since(began))), nil, nil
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
	secs, why := execWaitOf(wait)
	if why != "" {
		return "", 0, why, nil
	}
	box, why, err := s.madeBox(ctx, id, name)
	if why != "" || err != nil {
		return "", 0, why, err
	}
	if why, ok := notRunning[box.State]; ok {
		return "", 0, fmt.Sprintf(why, name), nil
	}
	return name, secs, "", nil
}

// execWaitOf is the seconds an exec tool waits, and why the call is refused when its wait is out of bounds.
func execWaitOf(wait *int) (int, string) {
	switch {
	case wait == nil:
		return defaultExecWait, ""
	case *wait < 0 || *wait > maxExecWait:
		return 0, fmt.Sprintf("wait_seconds is 0 to %d, not %d\n", maxExecWait, *wait)
	}
	return *wait, ""
}

// waitExec runs a wait or kill where the task's link is, telling a desk that asked for progress that it still waits.
// A wait this replica stops during answers as one whose time ran out with the exec running.
func (s *server) waitExec(ctx context.Context, req *mcp.CallToolRequest, tg execTarget, a execAsk, again string) (wire.BoxExecResult, string, error) {
	var got wire.BoxExecResult
	var why string
	var err error
	waited, stop := s.untilStopping(ctx)
	defer stop()
	if a.Op == "wait" {
		tg.used()
		defer tg.used()
	}
	tellWhile(ctx, req, cmp.Or(s.cfg.BoxProgress, 15*time.Second), fmt.Sprintf("exec %d in Box %s running", a.N, tg.as), func() {
		why, err = s.execOp(waited, tg.id, tg.box, a, &got, again)
	})
	switch {
	case why == "" && err == nil:
		s.commandSeen(ctx, tg, a, got)
		return got, "", nil
	case (waited.Err() == nil && !s.stopping()) || ctx.Err() != nil:
		return got, why, err
	case a.Op == "kill":
		return got, "this portal replica stopped before the kill ended\n" + again, nil
	}
	e := domain.Exec{Box: tg.box, N: a.N}
	return wire.BoxExecResult{BoxExecStarted: wire.BoxExecStarted{N: e.N, Log: e.Log(), RC: e.RC()}}, "", nil
}

// execOp asks the replica that holds the task's link to run a, and reads its answer into out. An ask cut short ends
// with again, what the agent calls next.
func (s *server) execOp(ctx context.Context, id domain.TaskID, name domain.BoxName, a execAsk, out any, again string) (string, error) {
	why, _, err := s.execAnswer(ctx, id, name, a, out, again)
	return why, err
}

// execAnswer is execOp that also tells whether the ask was cut short.
func (s *server) execAnswer(ctx context.Context, id domain.TaskID, name domain.BoxName, a execAsk, out any, again string) (string, bool, error) {
	ask, err := json.Marshal(a)
	if err != nil {
		return "", false, fmt.Errorf("write the exec ask: %w", err)
	}
	body, why, cut := s.atLink(ctx, id, boxAsk{method: http.MethodPost, name: name, sub: "/exec", body: ask, once: a.Op == "start", here: s.execOpHere})
	if why != "" {
		return cutLine(strings.TrimSuffix(why, "\n")+"\n", cut, again), cut, nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return "", false, fmt.Errorf("read the exec's answer: %w", err)
	}
	return "", false, nil
}

// execText is how an exec stands as the agent reads it: its output past byte after, then how it ended, that it was lost,
// or how to go on with it. The time is the command's own when the runner told it, else took, the caller's own wait.
func execText(name string, got wire.BoxExecResult, after int64, took time.Duration) string {
	text := outputText(got, after)
	if got.RanSeconds > 0 {
		took = time.Duration(got.RanSeconds) * time.Second
	}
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
