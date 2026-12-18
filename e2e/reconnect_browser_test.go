//go:build browser

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// While the runner's link is down, as when a deploy restarts the portal or the runner, the agent's session lives on in
// its desk. A person on the task page in a real headless Chrome reads that the terminal and the Box shell are
// reconnecting, not that the task has no live session, and both come back once the runner links again.
// MOOR_E2E_SHOTS, when set, names the folder the screenshots go to.
func TestTheTerminalAndTheBoxShellSayTheyAreReconnectingWhileTheRunnerRelinks(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	session := "reconnect-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	page := asPerson(t, l.pt.addr, "Mia") + "/tasks/" + string(l.id)
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	last := ""
	says := func(sel, prefix string) func() bool {
		return func() bool {
			got := ab("get", "text", sel)
			if got != last {
				t.Logf("%s says %q", sel, got)
				last = got
			}
			if strings.Contains(got, "no live session") {
				t.Errorf("%s says %q while the session lives on", sel, got)
			}
			return strings.HasPrefix(got, prefix)
		}
	}
	ab("set", "viewport", "1280", "800")

	ab("open", page+"/agent")
	eventually(t, 30*time.Second, "the terminal connected", says("#keys", "You have the keyboard"))
	l.runner.p.stop(t)
	eventually(t, 30*time.Second, "the terminal reconnecting", says("#keys", "Reconnecting to the agent…"))
	ab("screenshot", filepath.Join(shots, "term-reconnecting.png"))
	if k := ab("get", "text", "#keys"); strings.Contains(k, "no live session") {
		t.Fatalf("with the runner down the terminal says %q", k)
	}
	l.runner.restart()
	eventually(t, time.Minute, "the terminal back", says("#keys", "You have the keyboard"))
	ab("click", "#term")
	ab("keyboard", "type", "back-again")
	ab("press", "Enter")
	eventually(t, 30*time.Second, "the agent heard the line", func() bool {
		return strings.Contains(ab("get", "text", "#term .xterm-rows"), "standin heard: back-again")
	})
	ab("screenshot", filepath.Join(shots, "term-back.png"))

	ab("open", page+"/box")
	eventually(t, 30*time.Second, "the shell connected", says("#boxsays", "A shell of your own"))
	l.runner.p.stop(t)
	eventually(t, 30*time.Second, "the shell reconnecting", says("#boxkeys", "Reconnecting to Box main…"))
	ab("screenshot", filepath.Join(shots, "box-reconnecting.png"))
	l.runner.restart()
	eventually(t, time.Minute, "the shell back", says("#boxsays", "A shell of your own"))
	ab("click", "#boxterm-main")
	ab("keyboard", "type", "echo shell-back")
	ab("press", "Enter")
	eventually(t, 30*time.Second, "the new shell answered", func() bool {
		return strings.Count(ab("get", "text", "#boxterm-main .xterm-rows"), "shell-back") >= 2
	})
	ab("screenshot", filepath.Join(shots, "box-back.png"))
	l.cancel(t)
}
