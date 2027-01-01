package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// lineHosts is the machines of a portal that counts its Adds, since opening the dialog must make none.
type lineHosts struct {
	MachineService
	adds *int
}

func (lineHosts) Machines(context.Context) ([]domain.Machine, error) { return nil, nil }

func (l lineHosts) Add(context.Context, domain.Person) (domain.Enrolled, error) {
	*l.adds++
	return domain.Enrolled{}, nil
}

func pageWith(t *testing.T, cfg Config, rel RunnerReleases, path string) (string, int) {
	t.Helper()
	adds := 0
	cfg.UserHeader = "X-User"
	h, err := New(cfg, Deps{RunnerReleases: rel, Machines: lineHosts{adds: &adds}, BoxList: boxTasks})
	if err != nil {
		t.Fatal(err)
	}
	w := get(h, path, "text/html", "Mia")
	if w.Code != http.StatusOK {
		t.Fatalf("%s answered %d", path, w.Code)
	}
	return w.Body.String(), adds
}

func signedRelease() RunnerReleases { return verifiedReleases{sum: sumOf([]byte("runner"))} }

func inOrder(t *testing.T, what, body string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(body[at:], p)
		if i < 0 {
			t.Errorf("%s: %q is missing or out of order", what, p)
			return
		}
		at += i + len(p)
	}
}

func TestTheAddHostDialogOfAPortalThatServesJoinShLeadsWithTheLineToPasteAndMakesNoHost(t *testing.T) {
	t.Parallel()
	body, adds := pageWith(t, releasedConfig(), signedRelease(), "/hosts")
	inOrder(t, "the dialog", body,
		"On the host, paste this line.",
		"curl -fsSL "+installPortal+"/join.sh | sh",
		"It checks the host, then gives a link to approve in your browser. It needs no root.",
		"<summary>Other ways</summary>",
		"From your own computer, over ssh:",
		"moor host add user@host",
		"No moor command yet? Run",
		"curl -fsSL "+installPortal+"/install.sh | sh",
		"moor login")
	for _, not := range []string{`hx-post="/api/hosts"`, "Waiting for the host to link", "moor-runner join"} {
		if strings.Contains(body, not) {
			t.Errorf("the page of a portal that serves join.sh has %q, which opening the dialog would make a host for", not)
		}
	}
	if adds != 0 {
		t.Errorf("drawing the Hosts page added %d hosts, want none", adds)
	}
}

func TestTheAddHostDialogOfAPortalWithNoRealJoinShSaysItCannotAddAHostYet(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		cfg Config
		rel RunnerReleases
	}{
		"no runner release": {releasedConfig(), nil},
		"no public address": {Config{Build: installBuild, ReleaseURL: installRelease}, signedRelease()},
	} {
		body, adds := pageWith(t, c.cfg, c.rel, "/hosts")
		wantIn(t, name, body, `commandfor="hostdlg"`, "Add host", "This moor publishes no runner, so it cannot add a host yet.")
		for _, not := range []string{"On the host, paste this line.", "/join.sh", `hx-post="/api/hosts"`} {
			if strings.Contains(body, not) {
				t.Errorf("%s: the page has %q", name, not)
			}
		}
		if adds != 0 {
			t.Errorf("%s: drawing the page added %d hosts", name, adds)
		}
	}
}

func TestTheAddHostDialogLeavesOutTheInstallSentenceWhereThePortalServesNoInstallSh(t *testing.T) {
	t.Parallel()
	body, _ := pageWith(t, Config{PublicURL: installPortal}, signedRelease(), "/hosts")
	wantIn(t, "the dialog", body, "On the host, paste this line.", "moor host add user@host")
	if strings.Contains(body, "No moor command yet?") || strings.Contains(body, "/install.sh") {
		t.Error("the dialog tells to install a moor command that this portal does not publish")
	}
}

func TestTheBoxesPageSaysHowToGetInWhereThePortalServesInstallSh(t *testing.T) {
	t.Parallel()
	body, _ := pageWith(t, releasedConfig(), nil, "/boxes")
	inOrder(t, "the Boxes page", body,
		"Get in:", "ssh &lt;name&gt;.moor", "Set up once:", "curl -fsSL "+installPortal+"/install.sh | sh", "moor login", "<table")
	if n := strings.Count(body, "Get in:"); n != 1 {
		t.Errorf("the line shows %d times, want once", n)
	}
	wantIn(t, "a running Box's row", body, "ssh t12.moor", `aria-label="Copy ssh t12.moor"`)
}

func TestTheBoxesPageOfAPortalWithNoInstallShKeepsItsOldLine(t *testing.T) {
	t.Parallel()
	body, _ := pageWith(t, Config{PublicURL: installPortal}, nil, "/boxes")
	wantIn(t, "the Boxes page", body, "To get in from your terminal: moor login")
	if strings.Contains(body, "Get in:") || strings.Contains(body, "/install.sh") {
		t.Error("the page tells to install from a portal that publishes no command")
	}
}

func TestBoxesIsInTheRailAndNotInTheSettingsList(t *testing.T) {
	t.Parallel()
	body, _ := pageWith(t, Config{}, nil, "/hosts")
	nav := body[strings.Index(body, `aria-label="Organisation"`):]
	inOrder(t, "the Organisation list", nav, `href="/repositories"`, `href="/hosts"`, `href="/settings/connections"`)
	if strings.Contains(nav, `href="/boxes"`) {
		t.Error("the Settings list still carries Boxes")
	}
	wantIn(t, "the rail", body, `<a class="os-sidebar-link" href="/boxes"`)
}
