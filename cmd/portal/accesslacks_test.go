package main

import (
	"net/http"
	"slices"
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

func lackNotes(r *hookRig, id string) []string {
	var out []string
	for _, n := range r.notesOf(id) {
		if phase, _ := domain.NotePhase(n); phase == domain.PhaseGitHubAccess {
			out = append(out, n)
		}
	}
	return out
}

func TestATaskWhoseAppLacksCommitStatusesIsToldOnceHoweverManyTokensItGets(t *testing.T) {
	t.Parallel()
	r, ask := lackRig(t, granted("41", domain.ForgeRead))
	ask("41")
	ask("41")
	ask("41")
	want := "GitHub access: CI results are only partly readable: the moor GitHub App on example-org lacks Commit statuses: read. An organisation owner can approve them in the App's settings."
	if got := lackNotes(r, "41"); !slices.Equal(got, []string{want}) {
		t.Fatalf("notes %q, want the one %q", got, want)
	}
	r.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, "CI results are only partly readable", "lacks Commit statuses: read")
}

func TestATaskWhoseAppHoldsWhatItAsksIsToldNothing(t *testing.T) {
	t.Parallel()
	r, ask := lackRig(t, granted("41", domain.ForgeRead))
	r.fake.Grant(map[string]string{"contents": "read", "pull_requests": "read", "checks": "read", "statuses": "read"})
	ask("41")
	if got := lackNotes(r, "41"); len(got) != 0 {
		t.Errorf("notes %q, want none: the App holds every area the task asked", got)
	}
	r.do(get("Mia", "/tasks/41")).lacks(t, "not readable", "partly readable")
}

func TestOnlyATaskThatNamesAlertsAsksForThemAndIsToldWhenTheAppLacksThem(t *testing.T) {
	t.Parallel()
	r, ask := lackRig(t, granted("41", domain.ForgeRead), granted("42", domain.ForgeRead, domain.ForgeAlerts))
	held := map[string]string{"contents": "read", "pull_requests": "read", "checks": "read", "statuses": "read", "vulnerability_alerts": "read"}
	r.fake.Grant(held)
	ask("41")
	ask("42")
	asked := r.tokensFor("shop-web")
	asked = asked[len(asked)-2:]
	if len(asked) != 2 || asked[0].Permissions["vulnerability_alerts"] != "" || asked[1].Permissions["vulnerability_alerts"] != "read" {
		t.Fatalf("token requests %+v, want alerts asked by the second task alone", asked)
	}
	delete(held, "vulnerability_alerts")
	r.fake.Grant(held)
	ask("42")
	if got := lackNotes(r, "42"); len(got) != 1 || !strings.Contains(got[0], "Dependabot alerts are not readable: the moor GitHub App on example-org lacks Dependabot alerts: read.") {
		t.Errorf("notes %q, want one about Dependabot alerts", got)
	}
	if got := lackNotes(r, "41"); len(got) != 0 {
		t.Errorf("a task without the word was told %q", got)
	}
}
