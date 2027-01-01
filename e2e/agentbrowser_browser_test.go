//go:build browser

package e2e

import (
	"os/exec"
	"strings"
	"testing"
)

// htmxBusy matches what htmx marks until it settles a swap. It binds the swapped-in elements only then, so a press
// before that lands on an element with no behaviour yet.
const htmxBusy = `.htmx-added, .htmx-settling, .htmx-swapping, .htmx-request`

// presses are the agent-browser commands that act on the page, which wait for htmx to settle it first.
var presses = map[string]bool{"click": true, "press": true, "fill": true, "keyboard": true}

// agentBrowser drives the agent-browser session, closed when t ends, with flags after the session name.
func agentBrowser(t *testing.T, session string, flags ...string) func(args ...string) string {
	t.Helper()
	cmd := append([]string{"agent-browser", "--session", session}, flags...)
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	return func(args ...string) string {
		t.Helper()
		return agentBrowserRun(t, cmd, args...)
	}
}

// agentBrowserRun runs one agent-browser command line, cmd then args, and fails t when it fails.
func agentBrowserRun(t *testing.T, cmd []string, args ...string) string {
	t.Helper()
	if len(args) > 0 && presses[args[0]] {
		agentBrowserRun(t, cmd, "wait", "--fn", `!document.querySelector("`+htmxBusy+`")`)
	}
	out, err := exec.Command(cmd[0], append(cmd[1:len(cmd):len(cmd)], args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v: %s", strings.Join(cmd, " "), args, err, out)
	}
	return strings.TrimSpace(string(out))
}
