//go:build browser

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The sign-in in a real headless Chrome, through agent-browser, against the same rig. MOOR_SIGNIN_SHOTS names the
// folder for the screenshots. The browser ignores certificate errors, because the rig's CA is the test's own.
func TestTheSignInRoundTripInABrowser(t *testing.T) {
	shots := os.Getenv("MOOR_SIGNIN_SHOTS")
	if shots == "" {
		t.Fatal("MOOR_SIGNIN_SHOTS must name the folder for the screenshots")
	}
	must(t, os.MkdirAll(shots, 0o755))
	rig := startSignIn(t, "github")
	session := "signin-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("agent-browser", append([]string{"--session", session, "--ignore-https-errors"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	shot := func(name string) { ab("screenshot", filepath.Join(shots, name)) }
	ab("set", "viewport", "1280", "800")
	ab("open", rig.url+"/tasks")
	shot("1-signed-out.png")
	ab("click", "a.mo-signin-button")
	ab("wait", "button[value=authorize]")
	if u := ab("get", "url"); !strings.HasPrefix(u, rig.fake+"/login/oauth/authorize") {
		t.Fatalf("the sign-in action led to %s", u)
	}
	shot("2-forge-authorize.png")
	ab("click", "button[value=authorize]")
	ab("wait", "#account-button")
	if u, me := ab("get", "url"), ab("get", "attr", "#account-button", "aria-label"); u != rig.url+"/tasks" || !strings.Contains(me, "Mia Example") {
		t.Fatalf("after authorizing: at %s as %q", u, me)
	}
	shot("3-signed-in-tasks.png")
	ab("click", "#account-button")
	ab("wait", "#account-menu:popover-open")
	ab("click", "form[action='/signout'] button")
	ab("wait", "a.mo-signin-button")
	shot("4-signed-out-after-sign-out.png")
	if _, revoked := rig.forge(t); revoked != 1 {
		t.Fatalf("the forge saw %d revokes, want 1", revoked)
	}
}
