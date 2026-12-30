package docker

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// quietWindow covers Chromium's startup requests and its update checks, the first of which comes a minute in.
const quietWindow = 75 * time.Second

// localPage is served inside the Box on loopback, which Chromium never sends through a proxy.
const localPage = "http://127.0.0.1:8765/"

// TestBoxBrowserAsksForNoHostOnItsOwn leaves the Box's browsers on a local page for quietWindow after the last of them
// opened, started each way a browser starts on the display: agent-browser from the agent's shell, agent-browser from
// docker exec as moor's own tests and tools reach the Box, and a plain chromium from the agent's shell. They run at once,
// so one wait covers all three. The Box egress proxy must refuse nothing, as every outside request in that time would be
// a browser's own.
func TestBoxBrowserAsksForNoHostOnItsOwn(t *testing.T) {
	t.Parallel()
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
	agent := func(script string) (string, error) { return inBox(d, key.Task, script) }
	serve := "mkdir -p /tmp/page && echo '<title>local</title>ok' >/tmp/page/index.html && " +
		"(setsid python3 -m http.server 8765 --bind 127.0.0.1 -d /tmp/page </dev/null >/dev/null 2>&1 &) && sleep 2"
	if out, err := agent(serve); err != nil {
		t.Fatalf("serve the local page: %v: %s", err, out)
	}
	roads := browserRoads(d.name(key.Task, string(Box)), agent)
	blocked.mu.Lock()
	before := len(blocked.hosts)
	blocked.mu.Unlock()
	opened := openRoads(t, roads)
	time.Sleep(quietWindow - time.Since(opened))
	blocked.mu.Lock()
	asked := append([]string(nil), blocked.hosts[before:]...)
	blocked.mu.Unlock()
	if len(asked) > 0 {
		t.Errorf("a browser asked for hosts the Box does not allow, want none: %q\nits processes:\n%s", asked, browserProcesses(agent))
	}
	for _, r := range roads {
		if out, err := r.run(r.close); err != nil {
			t.Fatalf("%s: close: %v: %s", r.name, err, out)
		}
	}
}

// browserRoads are the three ways a browser starts on the display, run by the agent's shell or by docker exec into box.
func browserRoads(box string, agent func(string) (string, error)) []browserRoad {
	dockerExec := func(script string) (string, error) {
		out, err := exec.Command("docker", "exec", "-e", "DISPLAY=:0", "-e", "AGENT_BROWSER_NO_XVFB=1", box, "sh", "-c", script).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	return []browserRoad{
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
	}
}

// openRoads opens each road on the local page and gives the time the last one was open.
func openRoads(t *testing.T, roads []browserRoad) time.Time {
	t.Helper()
	var opened time.Time
	for _, r := range roads {
		if out, err := r.run(r.open); err != nil || !slices.Contains(strings.Split(out, "\n"), "local") {
			t.Fatalf("%s: open the local page: %v: %s", r.name, err, out)
		}
		opened = time.Now()
	}
	return opened
}

// browserProcesses tells which browsers run in the Box and how their agent-browser was started.
func browserProcesses(agent func(string) (string, error)) string {
	ps, _ := agent(`ps -eo args | grep -E '^/usr/lib/chromium/chromium ' | grep -v -- --type=; for p in $(pgrep -f agent-browser-linux); do ` +
		`echo "agent-browser $p: $(tr '\0' '\n' </proc/$p/environ | grep -E '^AGENT_BROWSER_(NO_VERSION_CHECK|ARGS)=' | tr '\n' ' ')"; done`)
	return ps
}

// browserRoad is one way a browser starts in the Box: open shows the local page and ends on its title, close ends it.
type browserRoad struct {
	name        string
	run         func(string) (string, error)
	open, close string
}
