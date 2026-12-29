package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// evidenceLines bounds each part of what a timed-out wait on the stand-in prints.
const evidenceLines = 200

// tracked is what a test started, so a wait that times out can read it back.
type tracked struct {
	procs   []*proc
	portals []*portal
}

var (
	trackMu sync.Mutex
	trackOf = map[*testing.T]*tracked{}
)

func track(t *testing.T, add func(*tracked)) {
	trackMu.Lock()
	defer trackMu.Unlock()
	k := trackOf[t]
	if k == nil {
		k = &tracked{}
		trackOf[t] = k
		t.Cleanup(func() {
			trackMu.Lock()
			defer trackMu.Unlock()
			delete(trackOf, t)
		})
	}
	add(k)
}

func trackedBy(t *testing.T) tracked {
	trackMu.Lock()
	defer trackMu.Unlock()
	if k := trackOf[t]; k != nil {
		return tracked{procs: append([]*proc(nil), k.procs...), portals: append([]*portal(nil), k.portals...)}
	}
	return tracked{}
}

// playOut is the stand-in's record of its tool calls, read from the desk now.
func playOut(t *testing.T, desk string) string {
	t.Helper()
	ctx, cancel := bounded(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", desk, "cat", "/desk/play.out")
	out, _ := cmd.Output()
	failIfStalled(t, ctx, desk, cmd)
	return string(out)
}

// promptHeard waits until the stand-in in desk has heard its prompt: a line said before then goes in with the prompt,
// as one message, rather than to the running agent.
func promptHeard(t *testing.T, desk string) {
	t.Helper()
	standinWait(t, desk, time.Minute, "the stand-in heard its prompt", func() bool {
		_, err := runCmd("docker", "exec", desk, "test", "-e", "/desk/prompt.heard")
		return err == nil
	})
}

// cleanupTime is what a test keeps of its deadline for its cleanup when a command into a container stalls.
const cleanupTime = 3 * time.Minute

// bounded is the test's context, ended early enough that a command which stalls fails its own test, with time left
// for cleanup, before the test binary's alarm ends every test at once.
func bounded(t *testing.T) (context.Context, context.CancelFunc) {
	if d, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), d.Add(-cleanupTime))
	}
	return context.WithCancel(t.Context())
}

// failIfStalled fails t when ctx ended cmd before it did, naming cmd and showing what the stand-in in desk holds.
func failIfStalled(t *testing.T, ctx context.Context, desk string, cmd *exec.Cmd) {
	t.Helper()
	if ctx.Err() != nil {
		t.Fatalf("%s ran until the test's deadline\n%s", strings.Join(cmd.Args, " "), standinEvidence(desk, trackedBy(t), nil))
	}
}

// standinWait is eventually for a wait on the stand-in in desk. When it times out, the failure also holds what the
// stand-in's record and heard.log, the task's screen and the portal and runner logs since the wait began hold then.
func standinWait(t *testing.T, desk string, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	k := trackedBy(t)
	marks := map[*proc]int64{}
	for _, p := range k.procs {
		if st, err := os.Stat(p.log); err == nil {
			marks[p] = st.Size()
		}
	}
	if !waitFor(limit, ok) {
		t.Fatalf("timed out after %s waiting for %s\n%s", limit, what, standinEvidence(desk, k, marks))
	}
}

func standinEvidence(desk string, k tracked, marks map[*proc]int64) string {
	var b strings.Builder
	part := func(title, body string) {
		fmt.Fprintf(&b, "--- %s (last %d lines) ---\n%s\n", title, evidenceLines, tail(strings.TrimRight(body, "\n"), evidenceLines))
	}
	for _, f := range []string{"play.out", "heard.log"} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, err := runCmdContext(ctx, "docker", "exec", desk, "cat", "/desk/"+f)
		cancel()
		if err != nil {
			out += err.Error()
		}
		part("the stand-in's "+f+" now", out)
	}
	id := strings.TrimSuffix(desk, "-desk")
	id = id[strings.LastIndex(id, "-")+1:]
	for _, pt := range k.portals {
		s, err := fetchScreen(pt, domain.TaskID(id))
		if err != nil {
			s = err.Error()
		}
		part("task "+id+"'s screen now, through the portal at "+pt.addr, s)
	}
	for _, p := range k.procs {
		if p.name != "portal" && p.name != "runner" {
			continue
		}
		raw, _ := os.ReadFile(p.log)
		from := min(marks[p], int64(len(raw)))
		part(p.name+" log since the wait began", string(raw[from:]))
	}
	return b.String()
}
