package e2e

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func newNamedBoxTask(t *testing.T, env ...string) *lazyTask {
	t.Helper()
	return newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}, env: env})
}

// boxTool runs one box verb as the agent's Bash tool does and fails the test unless it exits 0.
func boxTool(t *testing.T, desk, line string) string {
	t.Helper()
	out, errOut, code := deskShell(desk, line)
	if code != 0 {
		t.Fatalf("%q exited %d: %s%s", line, code, out, errOut)
	}
	return out
}

func boxList(t *testing.T, desk string) map[string]string {
	t.Helper()
	states := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(boxTool(t, desk, "box list")), "\n") {
		if name, state, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			states[name] = strings.TrimSpace(state)
		}
	}
	return states
}

const apiServe = `mkdir -p /tmp/api && echo api-says-hi > /tmp/api/index.html && cd /tmp/api && setsid -f python3 -m http.server 3000 >/dev/null 2>&1`

func TestNamedBoxWebLoadsAPageFromBoxAPIAndPublishesIt(t *testing.T) {
	l := newNamedBoxTask(t, "PORTAL_KEEP_WINDOW=30s")
	desk := l.name("desk")
	boxTool(t, desk, "box start api")
	boxTool(t, desk, "box exec api -- sh -c '"+apiServe+"'")
	boxTool(t, desk, "box start web")
	eventually(t, time.Minute, "Box api listening on port 3000", func() bool {
		_, _, code := deskShell(desk, "box exec api -- curl -sf http://localhost:3000/")
		return code == 0
	})
	var last string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the last fetch from Box web: %s", last)
		}
	})
	eventually(t, time.Minute, "Box web fetching http://api:3000", func() bool {
		out, errOut, code := deskShell(desk, "box exec web -- curl -sS -w ' http=%{http_code}' http://api:3000/")
		last = fmt.Sprintf("exit %d, %q %q", code, out, errOut)
		return code == 0 && strings.Contains(out, "api-says-hi")
	})
	shot := boxTool(t, desk, "box exec web -- sh -c 'agent-browser open http://api:3000/ >/dev/null && agent-browser get text body && agent-browser screenshot /share/api.png >/dev/null'")
	if !strings.Contains(shot, "api-says-hi") {
		t.Errorf("the browser in Box web read %q from http://api:3000, want api-says-hi", shot)
	}
	deskWrite(t, desk, "/share/api.html", `<p>Box web loaded api:3000.</p><img src="api.png">`)
	boxTool(t, desk, `publish /share/api.html --verdict "Box web loaded the page Box api serves on port 3000."`)
	if n := len(l.rows(t, domain.KindPublished)); n != 1 {
		t.Errorf("%d published rows, want 1", n)
	}
	eventually(t, 2*time.Minute, "the task done", taskIs(t, l.db, l.id, domain.Done))
	eventually(t, time.Minute, "every Box of the done task stopped", func() bool {
		boxes := domain.BoxStatesOf(l.rows(t, domain.KindBox))
		running := docker(t, "ps", "-q", "--filter", "label=moor.product="+l.prefix, "--filter", "name=-box")
		return len(boxes) == 2 && len(running) == 0 && !slices.ContainsFunc(boxes, func(b domain.NamedBox) bool { return b.State != domain.BoxStopped })
	})
	eventually(t, time.Minute, "the done task released", func() bool { return len(remaining(t, l.prefix)) == 0 })
}

func TestNamedBoxFifthIsRefusedEvenWithOneStopped(t *testing.T) {
	l := newNamedBoxTask(t)
	desk := l.name("desk")
	wakeBox(t, desk)
	for _, name := range []string{"api", "web", "db"} {
		boxTool(t, desk, "box start "+name)
	}
	boxTool(t, desk, "box stop db")
	out, errOut, code := deskShell(desk, "box start cache")
	if code != 125 || !strings.Contains(errOut, "this task already has 4 Boxes") {
		t.Errorf("the fifth start exited %d with %q%q, want 125 and the limit", code, out, errOut)
	}
	if _, ok := boxList(t, desk)["cache"]; ok {
		t.Error("box list shows the refused Box cache")
	}
	l.cancel(t)
}

func TestNamedBoxStopLeavesTheOtherRunning(t *testing.T) {
	l := newNamedBoxTask(t)
	desk := l.name("desk")
	boxTool(t, desk, "box start api")
	boxTool(t, desk, "box start web")
	boxTool(t, desk, "box stop api")
	if got := boxList(t, desk); got["api"] != string(domain.BoxStopped) || got["web"] != string(domain.BoxReady) {
		t.Errorf("box list after box stop api: %v, want api stopped and web ready", got)
	}
	if out := boxTool(t, desk, "box exec web -- echo still-here"); !strings.Contains(out, "still-here") {
		t.Errorf("box exec web after box stop api printed %q", out)
	}
	if got := boxList(t, desk); got["api"] != string(domain.BoxStopped) {
		t.Errorf("a command to web started api again: %v", got)
	}
	l.cancel(t)
}

func TestNamedBoxCancelLeavesNothingBehind(t *testing.T) {
	l := newNamedBoxTask(t)
	desk := l.name("desk")
	wakeBox(t, desk)
	boxTool(t, desk, "box start api")
	boxTool(t, desk, "box start web")
	if got := boxList(t, desk); len(got) != 3 {
		t.Fatalf("box list before cancel: %v, want main, api and web", got)
	}
	l.cancel(t)
	for _, kind := range []string{"ps -a", "volume ls", "network ls"} {
		args := append(strings.Fields(kind), "-q", "--filter", "label=moor.product="+l.prefix)
		mirrors := mirrorVolumes(t, l.prefix)
		if ps := slices.DeleteFunc(docker(t, args...), func(s string) bool { return s == "" || slices.Contains(mirrors, s) }); len(ps) > 0 {
			t.Errorf("docker %s by the task's label after cancel: %v", kind, ps)
		}
	}
}
