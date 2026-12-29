package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// quietWindow covers Chromium's startup requests and its update checks, the first of which comes a minute in.
const quietWindow = 75 * time.Second

// localPage is served inside the Box on loopback, which Chromium never sends through a proxy.
const localPage = "http://127.0.0.1:8765/"

// TestBoxBrowserAsksForNoHostOnItsOwn leaves the Box's browser on a local page for quietWindow, started each way a
// browser starts on the display: agent-browser from the agent's shell, agent-browser from docker exec as moor's own
// tests and tools reach the Box, and a plain chromium from the agent's shell. The Box egress proxy must refuse nothing,
// as every outside request in that time would be the browser's own.
func TestBoxBrowserAsksForNoHostOnItsOwn(t *testing.T) {
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "quiet", Run: 1, Gen: 1}
	portal, blocked := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	box := d.name(key.Task, string(Box))
	agent := func(script string) (string, error) { return inBox(d, key.Task, script) }
	dockerExec := func(script string) (string, error) {
		out, err := exec.Command("docker", "exec", "-e", "DISPLAY=:0", "-e", "AGENT_BROWSER_NO_XVFB=1",
			"-e", "AGENT_BROWSER_EXECUTABLE_PATH=/usr/bin/chromium", box, "sh", "-c", script).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	serve := "mkdir -p /tmp/page && echo '<title>local</title>ok' >/tmp/page/index.html && " +
		"(setsid python3 -m http.server 8765 --bind 127.0.0.1 -d /tmp/page </dev/null >/dev/null 2>&1 &) && sleep 2"
	if out, err := agent(serve); err != nil {
		t.Fatalf("serve the local page: %v: %s", err, out)
	}
	for _, r := range []browserRoad{
		{
			"agent-browser from the agent's shell", agent,
			"agent-browser --session shell open " + localPage + " && agent-browser --session shell get title", "agent-browser --session shell close",
		},
		{
			"agent-browser from docker exec", dockerExec,
			"agent-browser --session exec open " + localPage + " && agent-browser --session exec get title", "agent-browser --session exec close",
		},
		{
			"chromium from the agent's shell", agent,
			"(setsid chromium --no-sandbox " + localPage + " </dev/null >/tmp/chromium.log 2>&1 &) && sleep 3 && echo local", "pkill -f '^/usr/lib/chromium/chromium .*8765'",
		},
	} {
		if asked := r.askedFor(t, blocked); len(asked) > 0 {
			ps, _ := agent(`ps -eo args | grep -E '^/usr/lib/chromium/chromium ' | grep -v -- --type=; for p in $(pgrep -f agent-browser-linux); do ` +
				`echo "agent-browser $p: $(tr '\0' '\n' </proc/$p/environ | grep -E '^AGENT_BROWSER_(NO_VERSION_CHECK|ARGS)=' | tr '\n' ' ')"; done`)
			t.Errorf("%s asked for hosts the Box does not allow, want none: %q\nits processes:\n%s", r.name, asked, ps)
		}
		if out, err := r.run(r.close); err != nil {
			t.Fatalf("%s: close: %v: %s", r.name, err, out)
		}
	}
}

// browserRoad is one way a browser starts in the Box: open shows the local page and ends on its title, close ends it.
type browserRoad struct {
	name        string
	run         func(string) (string, error)
	open, close string
}

// askedFor opens the road's browser and gives the hosts the Box egress proxy refused in quietWindow from then.
func (r browserRoad) askedFor(t *testing.T, blocked *blockedHosts) []string {
	t.Helper()
	blocked.mu.Lock()
	before := len(blocked.hosts)
	blocked.mu.Unlock()
	start := time.Now()
	if out, err := r.run(r.open); err != nil || !strings.HasSuffix(out, "local") {
		t.Fatalf("%s: open the local page: %v: %s", r.name, err, out)
	}
	time.Sleep(quietWindow - time.Since(start))
	blocked.mu.Lock()
	defer blocked.mu.Unlock()
	return append([]string(nil), blocked.hosts[before:]...)
}
