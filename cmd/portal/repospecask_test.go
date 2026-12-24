package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	specV1      = "hosts:\n  - download.redis.io\n"
	specFonts   = "hosts:\n  - download.redis.io\n  - fonts.example.com\n"
	specSecrets = specFonts + "secrets:\n  quay:\n    hosts: [quay.io]\n    send: {basic_user: \"oursky+smartfridge\"}\n    allow: [\"GET /v2/**\"]\n"
)

type specAsk struct {
	ID       int64     `json:"id"`
	Kind     string    `json:"kind"`
	Answer   string    `json:"answer"`
	Expires  time.Time `json:"expires"`
	RepoSpec *struct {
		Base int    `json:"base"`
		Text string `json:"text"`
	} `json:"repo_spec"`
}

// proposeSpec sends the agent's proposed repo spec as the desk's propose --repo-spec does.
func (a *app) proposeSpec(task, key, why, text string) reply {
	a.t.Helper()
	body, _ := json.Marshal(map[string]any{"key": key, "kind": "propose", "text": why, "repo_spec": text})
	return a.do(asProxy(http.MethodPost, "/internal/tasks/"+task+"/asks", a.taskToken(task), string(body)))
}

func (a *app) proposedSpec(task, key, why, text string) specAsk {
	a.t.Helper()
	got := a.proposeSpec(task, key, why, text)
	var ask specAsk
	if err := json.Unmarshal([]byte(got.body), &ask); err != nil || got.code != http.StatusOK || ask.RepoSpec == nil {
		a.t.Fatalf("propose a repo spec: %d %v %s", got.code, err, got.body)
	}
	return ask
}

func (a *app) answerSpec(task string, ask specAsk, answer string) reply {
	a.t.Helper()
	path := "/api/tasks/" + task + "/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	return a.do(req{method: http.MethodPost, path: path, person: "Mia", json: true, body: `{"answer":"` + answer + `"}`})
}

func (a *app) asksOf(task string) []specAsk {
	a.t.Helper()
	var out struct{ Asks []specAsk }
	got := a.do(get("Mia", "/api/tasks/"+task+"/asks"))
	if err := json.Unmarshal([]byte(got.body), &out); err != nil {
		a.t.Fatalf("asks of %s: %v %s", task, err, got.body)
	}
	return out.Asks
}

func TestARepoSpecProposalIsAnAskOverTheNewestVersionThatTheTaskWaitsOn(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "s1", "Allow fonts.example.com\n\nThe build fetches its fonts there and got a 403.", specFonts)
	if ask.Kind != "propose" || ask.RepoSpec.Base != 1 || ask.RepoSpec.Text != specFonts || !ask.Expires.IsZero() {
		t.Fatalf("ask %+v, want a propose over v1 that a person-started task never expires", ask)
	}
	if again := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts); again.ID != ask.ID {
		t.Errorf("the same key opened ask %d after %d", again.ID, ask.ID)
	}
	if task, err := a.store().Load(context.Background(), "41"); err != nil || task.State != domain.Waiting {
		t.Fatalf("the task is %s (%v), want it waiting on the proposal", task.State, err)
	}
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "The agent proposes a change to this repository&#39;s settings", "over v1", "Allow fonts.example.com",
		`data-answer="Apply"`, `data-answer="Drop"`)
	page.hasDiffLine(t, "added", "+   - fonts.example.com")
	a.do(get("Mia", "/api/tasks?for=you")).has(t, http.StatusOK, "repository settings change: Allow fonts.example.com")
}

func TestApplyingARepoSpecProposalSavesTheNextVersionNotingTheTaskAndTheAsk(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "s1", "Allow fonts.example.com and the quay pull secret", specSecrets)
	a.answerSpec("41", ask, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	spec, err := a.store().LatestRepoSpec(context.Background(), shopWeb)
	if err != nil || spec.N != 2 || spec.Text != specSecrets || !strings.Contains(spec.Note, "task #41") ||
		!strings.Contains(spec.Note, "ask #"+strconv.FormatInt(ask.ID, 10)) || spec.SavedBy != "Mia" {
		t.Fatalf("repo spec v%d %q note %q by %q (%v), want v2 with the proposed text noting the task and the ask", spec.N, spec.Text, spec.Note, spec.SavedBy, err)
	}
	if got := rulesFor(a.boxPolicy(tk, "41"), "fonts.example.com"); len(got) != 1 {
		t.Errorf("fonts.example.com rules %+v after Apply, want one", got)
	}
	for _, r := range rulesFor(a.boxPolicy(tk, "41"), "quay.io") {
		if r.Inject != nil && r.Set {
			t.Errorf("the proposed secret %q has a value set; a person sets it", r.Credential)
		}
	}
	a.answerSpec("41", ask, "Apply").has(t, http.StatusConflict, "answered already")
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, "Apply · ")
}

func TestARepoSpecProposalWhoseBaseMovedOnGoesStaleOnApply(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts)
	a.saveSpec(shopWeb, 1, "hosts:\n  - archive.debian.org\n")
	a.answerSpec("41", ask, "Apply").has(t, http.StatusConflict, "stale", "v2")
	if spec, err := a.store().LatestRepoSpec(context.Background(), shopWeb); err != nil || spec.N != 2 || strings.Contains(spec.Text, "fonts") {
		t.Fatalf("repo spec v%d %q (%v), want the person's v2 untouched", spec.N, spec.Text, err)
	}
	if got := a.asksOf("41"); len(got) != 1 || got[0].Answer != domain.StaleAnswer {
		t.Fatalf("asks %+v, want the proposal stale", got)
	}
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, "stale: this repository&#39;s settings moved on past v1")
}

func TestARepositorySettingsApplyOverAMovedBaseIsStale(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts)
	a.saveSpec(shopWeb, 1, "hosts:\n  - archive.debian.org\n")
	path := "/inbox/tasks/41/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	got := a.do(req{method: http.MethodPost, path: path, person: "Mia", form: url.Values{"pick": {"Apply"}}, headers: map[string]string{"HX-Request": "true"}})
	got.has(t, http.StatusOK, "The repository settings changed first, so nothing was applied. Moved to Done.")
	got.lacks(t, "the repository spec moved on", "Repositories screen")
	if got := a.asksOf("41"); len(got) != 1 || got[0].Answer != domain.StaleAnswer {
		t.Errorf("asks %+v, want the proposal stale", got)
	}
}

func TestAStaleApplyOnATaskPageSaysTheRepositorySettingsChangedFirst(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts)
	a.saveSpec(shopWeb, 1, "hosts:\n  - archive.debian.org\n")
	got := a.answerSpec("41", ask, "Apply")
	got.has(t, http.StatusConflict, `"stale":"The repository settings changed first, so nothing was applied."`)
	got.lacks(t, "saved task", "organisation")
}

func TestDroppingARepoSpecProposalSavesNothing(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	ask := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts)
	if ask.RepoSpec.Base != 0 {
		t.Errorf("base %d with no spec saved, want 0", ask.RepoSpec.Base)
	}
	a.answerSpec("41", ask, "Maybe").has(t, http.StatusConflict, "Apply or Drop")
	a.answerSpec("41", ask, "Drop").has(t, http.StatusOK, `"answer":"Drop"`)
	if _, err := a.store().LatestRepoSpec(context.Background(), shopWeb); err == nil {
		t.Error("a dropped proposal saved a repo spec")
	}
}

func TestARepoSpecProposalTheOrgSettingsRefuseOpensNoAsk(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.proposeSpec("41", "s1", "Reach the model", "hosts:\n  - api.anthropic.com\n").has(t, http.StatusConflict, "api.anthropic.com")
	a.proposeSpec("41", "s2", "Nothing new", "").has(t, http.StatusConflict, "same as v0")
	if got := a.asksOf("41"); len(got) != 0 {
		t.Fatalf("asks %+v, want none", got)
	}
}

func TestARepoSpecProposalOfASpecStartedTaskEndsUnansweredAfterTheAskExpiry(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com"; c.askExpiry = 50 * time.Millisecond })
	a.do(put("Mia", 0, accessDoc)).has(t, http.StatusOK)
	a.seed(fromSpec(seeded("45", 1, domain.Running, "Mia"), "nightly"))
	ask := a.proposedSpec("45", "s1", "Allow fonts.example.com", specFonts)
	if ask.Expires.IsZero() {
		t.Fatalf("ask %+v of a spec-started task, want it to expire", ask)
	}
	time.Sleep(time.Until(ask.Expires) + 10*time.Millisecond)
	a.answerSpec("45", ask, "Apply").has(t, http.StatusConflict, "unanswered")
	a.do(get("Mia", "/tasks/45")).has(t, http.StatusOK, "nobody answered in time")
}
