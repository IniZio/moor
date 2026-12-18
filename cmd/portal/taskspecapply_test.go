package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// cy pushes to shop-web and reaches docs-site, which ana does not.
var cy = githubtest.User{ID: 3003, Login: "cy", Name: "Cy Example", Repositories: []string{"example-org/shop-web", "example-org/docs-site"}}

// proposeDocs has task 61, a prompt task on shop-web, propose reading docs-site, and gives the answer route of the ask.
func (r *reachRig) proposeDocs(b *browser) string {
	r.t.Helper()
	v1 := r.startOwn("61")
	if _, isErr := r.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(r.t, v1)}); isErr {
		r.t.Fatal("the proposal was refused")
	}
	var listed struct{ Asks []taskSpecAsk }
	if err := json.Unmarshal([]byte(b.call(get("", "/api/tasks/61/asks")).body), &listed); err != nil || len(listed.Asks) != 1 {
		r.t.Fatalf("asks %+v, %v", listed, err)
	}
	return "/api/tasks/61/asks/" + strconv.FormatInt(listed.Asks[0].ID, 10) + "/answer"
}

func apply(path string) req {
	return req{method: http.MethodPost, path: path, json: true, body: `{"answer":"Apply"}`}
}

func TestAnApplyGrantsOnlyWhatThePersonApplyingReaches(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a, c := r.as(ana), r.as(cy)
	path := r.proposeDocs(a)
	a.call(apply(path)).has(t, http.StatusConflict, "This change grants read on example-org/docs-site, which you cannot grant: example-org/docs-site is not among the repositories you reach through the app.")
	if got := r.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Fatalf("a refused Apply moved the task to spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
	if v, err := r.store().LatestTaskSpec(context.Background(), "task/61"); err != nil || v.N != 1 {
		t.Fatalf("a refused Apply saved task/61 v%d (%v)", v.N, err)
	}
	c.call(apply(path)).has(t, http.StatusOK, `"answer":"Apply"`)
	if got := r.loadTask("61"); got.SpecVersion != 2 || !slices.Equal(got.Grant(docsSite), []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("after cy's Apply the task is at spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
}

func TestAProposalIsMadeAndAppliedOnlyWhileItsTaskIsLive(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	if _, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1)}); isErr {
		t.Fatal("the proposal was refused")
	}
	ask := a.taskSpecAsks("61")[0]
	if _, err := a.service().Cancel(context.Background(), "61"); err != nil {
		t.Fatal(err)
	}
	a.answerAsk("61", ask.ID, "Apply").has(t, http.StatusConflict, "task 61 is cancelled, so its spec takes no change from this proposal")
	if got := a.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Errorf("an Apply after the task ended moved it to spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
	a.do(get("Mia", "/tasks/61")).has(t, http.StatusOK, "unanswered: the task ended, so its change can no longer be applied")
	text, isErr := a.propose("61", map[string]any{"why": "Read more docs", "task_spec": withDocs(t, v1) + "# more\n"})
	if !isErr || text != "this task is cancelled, so it proposes no change to its spec\n" {
		t.Errorf("a proposal of an ended task: error %v, text %q", isErr, text)
	}
}

func TestTheCardSaysHowApplyMovesAccessFromTheGrantsItWrites(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	long := strings.Repeat("Read every page of the guide before you answer. ", 30)
	widened := "name: \"Look around\"\non:\n  workflow_dispatch:\nprompt: |\n  " + long + "\n  permissions: {forge: {example-org/legacy: [push]}}\n" +
		"permissions:\n  forge:\n    \".\": [read, push]\n" + docsLine
	promptOnly := strings.Replace(v1, "Look around", "Look around twice", 1)
	narrowed := strings.Replace(v1, "permissions:\n  forge:\n    \".\": [read]\n", "", 1)
	for _, text := range []string{widened, promptOnly, narrowed} {
		if got, isErr := a.propose("61", map[string]any{"why": "Change access", "task_spec": text}); isErr {
			t.Fatalf("the proposal was refused: %s", got)
		}
	}
	page := a.do(get("Mia", "/tasks/61"))
	page.has(t, http.StatusOK, "<li>Adds push on example-org/shop-web</li><li>Adds read on example-org/docs-site</li>",
		"<li>No change to access.</li>", "<li>Removes read on example-org/shop-web</li>", "Its other changes are saved but do not change this task.")
	page.lacks(t, "on example-org/legacy</li>")
}

func TestASavedSpecsTaskKeepsTheForgeRefusalRowLineItHadBefore(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(fromSpec(seeded("45", 1, domain.Running, "Mia"), "pr-evidence"))
	report := `{"task":"45","host":"github.com","port":443,"method":"GET","path":"/example-org/docs-site.git/info/refs","rule":"github-git","entry":"GET /example-org/docs-site.git/info/refs","reason":"forge_not_granted"}`
	a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint("45", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/45"))
	page.has(t, http.StatusOK, "Give GitHub read access in the saved task, or pick it on a new task")
	page.lacks(t, "proposed change to the task&#39;s spec")
}

// Apply of a task spec proposal goes through one route, the person's answer route: a service token is refused there for
// a saved spec's proposal as for an own spec's, and a person who only reads the task's repository is refused too.
func TestOnlyAPersonWhoChangesTheTaskAppliesATaskSpecProposal(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a, b := r.as(ana), r.as(ben)
	path := r.proposeDocs(a)
	b.call(apply(path)).has(t, http.StatusForbidden, readBen)
	if got := r.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Errorf("a person who only reads shop-web moved the task to spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}

	r.seed(fromSavedSpec(seeded("45", 5, domain.Running, "Kim"), "pr-evidence"))
	if _, err := r.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/pr-evidence.yaml", Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	if text, isErr := r.propose("45", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, evidenceSpec)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	tok := a.mint("nightly")
	var listed struct{ Asks []taskSpecAsk }
	if err := json.Unmarshal([]byte(r.do(asService(http.MethodGet, "/api/tasks/45/asks", tok, "")).body), &listed); err != nil || len(listed.Asks) != 1 {
		t.Fatalf("asks %+v, %v", listed, err)
	}
	saved := "/api/tasks/45/asks/" + strconv.FormatInt(listed.Asks[0].ID, 10) + "/answer"
	r.do(asService(http.MethodPost, saved, tok, `{"answer":"Apply"}`)).has(t, http.StatusConflict, "a person decides a proposal")
	b.call(apply(saved)).has(t, http.StatusForbidden, readBen)
	if v, err := r.store().LatestTaskSpec(context.Background(), "tasks/pr-evidence.yaml"); err != nil || v.N != 1 {
		t.Errorf("tasks/pr-evidence.yaml v%d (%v), want v1 kept", v.N, err)
	}
}
