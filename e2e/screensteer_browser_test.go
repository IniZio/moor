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

// Mia and Ann have one task's Screen tab open in real headless Chromes while the Box's browser shows a page that counts
// clicks. Mia takes the screen over, clicks the page through the tab, and Ann's strip says Mia has the screen; then Mia
// hands it back. MOOR_E2E_SHOTS names the folder the two screenshots go to.
func TestAPersonTakesOverTheScreenClicksThePageAndHandsItBack(t *testing.T) {
	l := newLazyTask(t, lazyOpts{})
	if out := callTool(t, mcpEndpoint(l.pt, l.id), taskToken(t, l.id), "box_start", map[string]any{"name": "main"}); !strings.Contains(out, "ready") {
		t.Fatalf("box_start: %q", out)
	}
	shots := os.Getenv("MOOR_E2E_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	box := l.name("box")
	inBox := func(args ...string) string {
		t.Helper()
		env := []string{"exec", "-e", "DISPLAY=:0", "-e", "AGENT_BROWSER_NO_XVFB=1", "-e", "AGENT_BROWSER_EXECUTABLE_PATH=/usr/bin/chromium", box}
		return mustRun(t, "docker", append(env, args...)...)
	}
	inBox("agent-browser", "open", countPage)
	count := func() string { return strings.TrimSpace(inBox("agent-browser", "get", "text", "#b")) }

	browser := func(person string) func(args ...string) string {
		page := asPerson(t, l.pt.addr, person) + "/tasks/" + string(l.id) + "/screen"
		session := "steer-" + strings.ToLower(person) + "-" + randHex(t, 4)
		t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
		ab := func(args ...string) string {
			t.Helper()
			out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("%s: agent-browser %v: %v: %s", person, args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		ab("set", "viewport", "1600", "1000")
		ab("open", page)
		return ab
	}
	says := func(ab func(...string) string, who, want string) {
		t.Helper()
		eventually(t, 30*time.Second, who+"'s strip saying "+want, func() bool { return ab("get", "text", "#screensays") == want })
	}
	mia, ann := browser("Mia"), browser("Ann")
	says(mia, "Mia", "You are watching the agent's screen.")
	says(ann, "Ann", "You are watching the agent's screen.")
	eventually(t, 30*time.Second, "two viewers in the Box", func() bool { return len(viewersIn(t, box)) == 2 })

	mia("click", "#screenhand")
	says(mia, "Mia", "You have the screen.")
	says(ann, "Ann", "Mia has the screen.")
	eventually(t, 30*time.Second, "Mia's steering viewer in the Box", func() bool {
		for _, v := range viewersIn(t, box) {
			if !strings.Contains(v, "-viewonly") {
				return true
			}
		}
		return false
	})
	time.Sleep(2 * time.Second)
	mia("click", "iframe.mo-screen-frame")
	eventually(t, 30*time.Second, "Mia's click counted on the Box's page", func() bool { return count() == "1" })
	time.Sleep(time.Second)
	mia("screenshot", filepath.Join(shots, "screen-steer-holding.png"))
	ann("screenshot", filepath.Join(shots, "screen-steer-watcher.png"))
	ann("click", "iframe.mo-screen-frame")
	time.Sleep(2 * time.Second)
	if got := count(); got != "1" {
		t.Errorf("after Ann's click as a watcher the page counted %s, want 1", got)
	}

	if got := mia("get", "text", "#screenhand"); got != "Hand back" {
		t.Fatalf("Mia's button reads %q, want Hand back", got)
	}
	mia("click", "#screenhand")
	says(mia, "Mia", "You are watching the agent's screen.")
	says(ann, "Ann", "You are watching the agent's screen.")
	eventually(t, 30*time.Second, "the screen handed back", func() bool { return len(l.rows(t, domain.KindScreenReturned)) == 1 })
	time.Sleep(2 * time.Second)
	mia("click", "iframe.mo-screen-frame")
	time.Sleep(2 * time.Second)
	if got := count(); got != "1" {
		t.Errorf("after Mia handed back her click counted, the page reads %s", got)
	}
	l.cancel(t)
}
