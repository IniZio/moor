package e2e

import (
	"regexp"
	"strconv"
	"testing"
)

// The desk's exec tools, called with the task's token as the desk calls them, run a command in a Box, leave one that
// outlives its wait running with an id, and kill it. A person then reaches the same Box with ssh.
func TestTheExecToolsRunWaitOutAndKillACommandInABox(t *testing.T) {
	l := newNamedBoxTask(t)
	tool := func(name string, args map[string]any) string {
		return callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), name, args)
	}
	if out := tool("box_start", map[string]any{"name": "web"}); !regexp.MustCompile(`^web ready in `).MatchString(out) {
		t.Fatalf("box_start web: %q", out)
	}
	if out := tool("box_exec", map[string]any{"name": "web", "command": "sh -c 'echo hi; exit 3'"}); !regexp.MustCompile(`^hi\nexit 3 after \d+s\n$`).MatchString(out) {
		t.Errorf("box_exec of echo hi, exit 3: %q", out)
	}
	out := tool("box_exec", map[string]any{"name": "web", "command": "sleep 300", "wait_seconds": 1})
	m := regexp.MustCompile(`^still running after \ds, exec (\d+), log /share/box/web/\d+\.log\n`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("box_exec of sleep 300 waiting 1s: %q", out)
	}
	n, err := strconv.Atoi(m[1])
	must(t, err)
	if out := tool("box_exec_kill", map[string]any{"name": "web", "exec": n}); !regexp.MustCompile(`^exit 143 after \d+s\n$`).MatchString(out) {
		t.Errorf("box_exec_kill of exec %d: %q", n, out)
	}
	sshIntoBox(t, l, "web")
	l.cancel(t)
}
