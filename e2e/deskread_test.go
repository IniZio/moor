package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// A desk with no Box answers reads itself: no Box start, no ssh. A command that is not a read asks the portal for
// the Box once, naming itself as the reason.
func TestReadsRunOnTheDeskAndOnlyOtherCommandsAskForTheBox(t *testing.T) {
	dockerTest(t)
	var mu sync.Mutex
	var reasons []string
	gw, _, err := net.SplitHostPort(gatewayAddr(t))
	must(t, err)
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	must(t, err)
	addr := ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Reason string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		reasons = append(reasons, r.URL.Path+" "+in.Reason)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"box":"started"}`))
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	desk := "deskread-" + randHex(t, 4)
	t.Cleanup(func() { _, _ = runCmd("docker", "rm", "-f", desk) })
	mustRun(t, "docker", "run", "-d", "--name", desk, "-e", "MOOR_PORTAL=http://"+addr, "-e", "MOOR_TASK=7",
		"-e", "MOOR_TASK_TOKEN=task.secret", "-e", "HARNESS_BOX_SSH=node@127.0.0.1", image("desk"))
	mustRun(t, "docker", "exec", desk, "bash.real", "-c", "mkdir -p /desk/log /share/tmp && cd /workspace && git init -q -b main && "+
		"printf 'shop\\nx marks\\n' > README.md && git add . && git -c user.name=a -c user.email=a@b commit -qm one")
	calls := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), reasons...) }

	for line, want := range map[string]string{
		"ls": "README.md", "rg x": "x marks", "git log -3": "one", "cat README.md | head": "shop",
		"source /s 2>/dev/null || true && eval 'ls -a' < /dev/null && pwd -P >| /share/tmp/t-cwd": ".git",
		`cat missing; echo "exit=$?"`: "exit=1\n", `box port web 3000; echo "exit=$?"`: "web:3000\nexit=0\n",
	} {
		out, errOut, code := deskShell(desk, line)
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("%q exited %d with %q, want %q: %s", line, code, out, want, errOut)
		}
	}
	if got := strings.TrimSpace(deskRead(t, desk, "/share/tmp/t-cwd")); got != "/workspace" {
		t.Errorf("the folder file holds %q", got)
	}
	log := deskRead(t, desk, "/desk/log/wrapper.log")
	if n := len(calls()); n != 0 || strings.Count(log, "END desk-read rc=0") != 6 || strings.Count(log, "END desk rc=0") != 1 || strings.Contains(log, " END rc=") {
		t.Fatalf("reads made %d portal calls, wrapper log:\n%s", n, log)
	}
	if out, err := runCmd("docker", "exec", desk, "/usr/local/bin/box", "confine", "/usr/bin/touch", "touch", "/workspace/made"); err == nil {
		t.Errorf("a confined touch wrote in /workspace: %s", out)
	}

	_, _, code := deskShell(desk, "npm test")
	if got := calls(); code == 0 || len(got) != 1 || got[0] != "/internal/tasks/7/box npm test" {
		t.Errorf("npm test exited %d and asked %q, want one start for npm test", code, got)
	}
}
