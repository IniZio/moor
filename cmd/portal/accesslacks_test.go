package main

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const githubRule = "rules:\n  github:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: \"*\"\n"

// lackRig is a portal whose GitHub rule gives tasks a token, on a fake GitHub whose installation is the default one:
// contents, pull requests and checks, and no commit statuses or Dependabot alerts.
func lackRig(t *testing.T, tasks ...domain.Task) (*hookRig, func(id string)) {
	t.Helper()
	r := newHookRig(t, defaultHome())
	cur := r.current()
	r.do(put("Mia", cur.Version, cur.Text+githubRule)).has(t, http.StatusOK)
	r.seed(tasks...)
	tk := newTokens(r.key)
	return r, func(id string) {
		r.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint(domain.TaskID(id), domain.BoxProxy), `{"task":"`+id+`","credential":"github"}`)).has(t, http.StatusOK)
	}
}

func granted(id string, actions ...domain.ForgeAction) domain.Task {
	t := seeded(id, 1, domain.Running, "Mia")
	t.Repos = []domain.TaskRepo{{Repo: t.Repo, Actions: actions}}
	return t
}

func TestATaskWhoseAppLacksChecksStartsWithATokenThatNamesNoChecksAndItsPageSaysNothingOfIt(t *testing.T) {
	t.Parallel()
	r, ask := lackRig(t, granted("41", domain.ForgeRead))
	r.fake.Grant(map[string]string{"contents": "read", "pull_requests": "read"})
	ask("41")
	ask("41")
	for _, tr := range r.tokensFor("shop-web") {
		if _, checks := tr.Permissions["checks"]; checks || tr.Permissions["contents"] != "read" {
			t.Errorf("token request %+v, want contents and no checks", tr.Permissions)
		}
	}
	for _, n := range r.notesOf("41") {
		if strings.Contains(n, "CI results") {
			t.Errorf("the task kept a note about CI results: %q", n)
		}
	}
	page := r.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "GitHub access")
	page.lacks(t, "CI results", "readable", "lacks Checks")
}

func TestOnlyATaskThatNamesAlertsAsksForThem(t *testing.T) {
	t.Parallel()
	r, ask := lackRig(t, granted("41", domain.ForgeRead), granted("42", domain.ForgeRead, domain.ForgeAlerts))
	r.fake.Grant(map[string]string{"contents": "read", "pull_requests": "read", "checks": "read", "statuses": "read", "vulnerability_alerts": "read"})
	ask("41")
	ask("42")
	asked := r.tokensFor("shop-web")
	asked = asked[len(asked)-2:]
	if asked[0].Permissions["vulnerability_alerts"] != "" || asked[1].Permissions["vulnerability_alerts"] != "read" {
		t.Fatalf("token requests %+v, want alerts asked by the second task alone", asked)
	}
}

func TestTheServiceLogSaysOnceForAnOwnerWhatItsAppLacks(t *testing.T) { //nolint:paralleltest // sets the process-wide slog output
	logs := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	_, ask := lackRig(t, granted("41", domain.ForgeRead), granted("42", domain.ForgeRead))
	for _, id := range []string{"41", "42", "41"} {
		ask(id)
	}
	lines := loggedLacks(logs.String())
	if len(lines) != 1 || !strings.Contains(lines[0], "owner=example-org") || !strings.Contains(lines[0], "Commit statuses: read") || !strings.Contains(lines[0], "level=INFO") {
		t.Fatalf("log lines %q after three tokens for one owner, want one info line naming the owner and Commit statuses: read", lines)
	}
}

func loggedLacks(log string) []string {
	var out []string
	for _, l := range strings.Split(log, "\n") {
		if strings.Contains(l, "optional permissions") {
			out = append(out, l)
		}
	}
	return out
}
