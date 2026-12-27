package main

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// ruledPrompts is shop-web's settings where prompts start with read and one push rule.
const ruledPrompts = "prompts:\n  permissions:\n    forge:\n      \".\": [read, {push: {branches: [\"release\"], paths: [\"docs/**\"]}}]\n"

func TestAllowForPromptsHereKeepsThePushRulePromptsAlreadyStartWith(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	if _, err := a.store().SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shopWeb, Text: ruledPrompts, By: "Ken", At: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ask := a.proposePush("61", a.startOwn("61"))
	a.answerAsk("61", ask.ID, allowPrompts).has(t, http.StatusOK, `"answer":"Allow for prompts here"`)
	v, err := a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb))
	if err != nil {
		t.Fatal(err)
	}
	spec, _, err := repoSpecParser{}.Read(v.Text)
	if err != nil || len(spec.Prompts.Forge) != 1 {
		t.Fatalf("shop-web's settings v%d do not read (%v):\n%s", v.N, err, v.Text)
	}
	got := spec.Prompts.Forge[0]
	want := domain.PushRule{Branches: []string{"release"}, Paths: []string{"docs/**"}}
	if v.N != 2 || !slices.Equal(got.Actions, []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}) || !slices.EqualFunc(got.Pushes, []domain.PushRule{want}, func(x, y domain.PushRule) bool {
		return slices.Equal(x.Branches, y.Branches) && slices.Equal(x.Paths, y.Paths)
	}) {
		t.Errorf("settings v%d start prompts with %v and rules %v, want v2 with read, push and the rule %v kept:\n%s", v.N, got.Actions, got.Pushes, want, v.Text)
	}
}

func TestAllowForPromptsHereIsRefusedOnceTheTaskHasEnded(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	ask := a.proposePush("61", a.startOwn("61"))
	if r := a.do(hx(req{method: http.MethodPost, path: "/api/tasks/61/stop", person: "Mia"})); r.code != http.StatusOK {
		t.Fatalf("stop: %d %s", r.code, r.body)
	}
	a.answerAsk("61", ask.ID, allowPrompts).has(t, http.StatusConflict)
	if v, _ := a.promptsStartWith(); v.N != 0 {
		t.Errorf("a press after the task ended saved shop-web's settings v%d", v.N)
	}
	if got := a.loadTask("61"); got.SpecVersion != 1 {
		t.Errorf("a press after the task ended moved it to spec v%d", got.SpecVersion)
	}
}
