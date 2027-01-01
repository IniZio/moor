//go:build browser

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type handRig struct {
	l     *lazyTask
	ab    func(args ...string) string
	shots string
	count func() string
}

func newHandRig(t *testing.T, l *lazyTask, addr string) handRig {
	t.Helper()
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	g := handRig{l: l, shots: os.Getenv("MOOR_E2E_SHOTS")}
	if g.shots == "" {
		g.shots = t.TempDir()
	}
	inBox := func(args ...string) string {
		t.Helper()
		env := []string{"exec", "-e", "DISPLAY=:0", "-e", "AGENT_BROWSER_NO_XVFB=1", "-e", "AGENT_BROWSER_EXECUTABLE_PATH=/usr/bin/chromium", l.name("box")}
		return mustRun(t, "docker", append(env, args...)...)
	}
	inBox("agent-browser", "open", countPage)
	g.count = func() string { return strings.TrimSpace(inBox("agent-browser", "get", "text", "#b")) }
	page := asPerson(t, addr, "Mia") + "/tasks/" + string(l.id) + "/screen"
	session := "hand-" + randHex(t, 4)
	t.Cleanup(func() { _, _ = runCmd("timeout", "20", "agent-browser", "--session", session, "close") })
	g.ab = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("timeout", append([]string{"60", "agent-browser", "--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	g.ab("set", "viewport", "1600", "1000")
	g.ab("open", page)
	g.shows(t, "You are watching the agent's screen.", "Take over", "")
	eventually(t, 30*time.Second, "a viewer in the Box", func() bool { return len(viewersIn(t, l.name("box"))) == 1 })
	return g
}

func (g handRig) shows(t *testing.T, says, hand, shot string) {
	t.Helper()
	strip := func() string { return g.ab("get", "text", "#screensays") + " | " + g.ab("get", "text", "#screenhand") }
	want := says + " | " + hand
	for deadline := time.Now().Add(30 * time.Second); strip() != want; time.Sleep(500 * time.Millisecond) {
		if time.Now().After(deadline) {
			if shot != "" {
				g.ab("screenshot", filepath.Join(g.shots, shot))
			}
			t.Fatalf("the strip reads %q with rows taken=%d returned=%d, want %q", strip(), len(g.l.rows(t, domain.KindScreenTaken)), len(g.l.rows(t, domain.KindScreenReturned)), want)
		}
	}
}

// clickDisplay clicks the display once the frame shows it, as Connecting… clears, so a click lands on a live viewer.
func (g handRig) clickDisplay(t *testing.T) {
	t.Helper()
	eventually(t, 30*time.Second, "the display shown in the frame", func() bool {
		s := g.ab("snapshot", "-s", "iframe.mo-screen-frame")
		return strings.Contains(s, "Iframe") && !strings.Contains(s, "StaticText")
	})
	g.ab("click", "iframe.mo-screen-frame")
	time.Sleep(2 * time.Second)
}

func (g handRig) rowsAre(t *testing.T, taken, returned int) {
	t.Helper()
	if got, back := len(g.l.rows(t, domain.KindScreenTaken)), len(g.l.rows(t, domain.KindScreenReturned)); got != taken || back != returned {
		t.Fatalf("rows taken=%d returned=%d, want taken=%d returned=%d", got, back, taken, returned)
	}
}

// Mia's page is on the replica without the Box's link, as half the live pages are, and still shows her holding the screen.
func TestAScreenTakenOnTheReplicaWithoutTheLinkIsHandedBackOnce(t *testing.T) {
	l := newLazyTask(t, lazyOpts{peers: true})
	env := []string{"PORTAL_INTERNAL_SECRET=" + peerSecret}
	for _, e := range l.pt.env {
		if !strings.HasPrefix(e, "PORTAL_INTERNAL_") {
			env = append(env, e)
		}
	}
	viewing := &portal{bin: l.pt.bin, addr: gatewayAddr(t), dsn: l.pt.dsn, env: env}
	viewing.env = append(viewing.env, "PORTAL_INTERNAL_URL=http://"+viewing.addr)
	viewing.start(t)
	g := newHandRig(t, l, viewing.addr)

	g.ab("eval", "window.__redraws = 0; document.addEventListener('htmx:afterSwap', () => window.__redraws++)")
	g.ab("click", "#screenhand")
	g.shows(t, "You have the screen.", "Hand back", "screen-handback-stuck.png")
	eventually(t, 30*time.Second, "a redraw of the page", func() bool { return g.ab("eval", "window.__redraws") != "0" })
	g.shows(t, "You have the screen.", "Hand back", "screen-handback-stuck.png")
	g.clickDisplay(t)
	if got := g.count(); got != "1" {
		t.Fatalf("Mia's click while she holds the screen counted %s, want 1", got)
	}

	g.ab("click", "#screenhand")
	time.Sleep(5 * time.Second)
	g.rowsAre(t, 1, 1)
	g.shows(t, "You are watching the agent's screen.", "Take over", "")
	g.ab("screenshot", filepath.Join(g.shots, "screen-handback-returned.png"))
	g.clickDisplay(t)
	if got := g.count(); got != "1" {
		t.Errorf("after the hand back Mia's click counted, the page reads %s", got)
	}
	l.cancel(t)
}

// A second click on Take over while the first take over is in flight takes nothing again and hands nothing back.
func TestASecondClickOnTakeOverInFlightKeepsTheOneTakeOver(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	g := newHandRig(t, l, l.pt.addr)

	g.ab("click", "#screenhand")
	time.Sleep(600 * time.Millisecond)
	if got := g.ab("get", "text", "#screenhand"); got != "Take over" {
		t.Fatalf("0.6 s after Take over the button reads %q: the take over was not in flight", got)
	}
	g.ab("click", "#screenhand")
	time.Sleep(5 * time.Second)
	g.rowsAre(t, 1, 0)
	g.shows(t, "You have the screen.", "Hand back", "")
	l.cancel(t)
}
