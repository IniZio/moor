package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
)

const allowPrompts = "Allow for prompts here"

// proposePush has task id's agent propose push on its own repository, over the stored prompt v1 its start wrote.
func (a *app) proposePush(id, v1 string) taskSpecAsk {
	a.t.Helper()
	v2 := strings.Replace(v1, "\".\": [read]", "\".\": [read, push]", 1)
	if text, isErr := a.propose(id, map[string]any{"why": "Push the fix\n\nThe fix needs a branch.", "task_spec": v2}); isErr {
		a.t.Fatalf("the proposal was refused: %s", text)
	}
	return a.taskSpecAsks(id)[0]
}

// promptsStartWith is the GitHub access shop-web's newest settings give a prompt started there.
func (a *app) promptsStartWith() (domain.SettingsVersion, []domain.ForgeAction) {
	a.t.Helper()
	v, err := a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SettingsVersion{}, nil
	}
	if err != nil {
		a.t.Fatal(err)
	}
	spec, _, err := repoSpecParser{}.Read(v.Text)
	if err != nil || len(spec.Prompts.Forge) == 0 {
		return v, nil
	}
	return v, spec.Prompts.Forge[0].Actions
}

func TestAllowForPromptsHereAppliesTheTaskAndWritesTheRepositoryLine(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	ask := a.proposePush("61", a.startOwn("61"))
	also := "Also lets every new prompt on example-org/shop-web start with push."
	a.do(get("Mia", "/tasks/61")).has(t, http.StatusOK, `data-answer="Apply"`, `data-answer="Allow for prompts here"`, `data-answer="Drop"`, also)
	a.do(get("Mia", "/inbox")).has(t, http.StatusOK, `name="pick" value="Allow for prompts here"`, also)

	a.answerAsk("61", ask.ID, allowPrompts).has(t, http.StatusOK, `"answer":"Allow for prompts here"`)
	got := a.loadTask("61")
	push := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	if got.SpecVersion != 2 || !slices.Equal(got.Grant(shopWeb), push) {
		t.Fatalf("after the press the task is at spec v%d with %v on shop-web, want v2 with read and push", got.SpecVersion, got.Grant(shopWeb))
	}
	v, prompts := a.promptsStartWith()
	if v.N != 1 || v.SavedBy != "Mia" || !slices.Equal(prompts, push) {
		t.Fatalf("shop-web's settings v%d by %q start prompts with %v, want v1 by Mia with read and push:\n%s", v.N, v.SavedBy, prompts, v.Text)
	}
	a.do(get("Mia", "/tasks/61")).has(t, http.StatusOK, "Applied v2 here. Prompts on example-org/shop-web now start with read, push (settings version 1).")

	specs := repospec.New(a.store(), repoSpecParser{}, systemClock{}, nil, nil, "")
	svc := task.New(a.store(), systemClock{}, task.Config{PromptForge: specs.PromptForge})
	if _, err := svc.StartByPerson(context.Background(), task.StartInput{ID: "63", Repo: shopWeb, Prompt: "Fix it", By: "Mia", RepoDefault: true}); err != nil {
		t.Fatal(err)
	}
	if next := a.loadTask("63"); !slices.Equal(next.Grant(shopWeb), push) {
		t.Errorf("the next prompt on shop-web starts with %v, want read and push", next.Grant(shopWeb))
	}
}

func TestAllowForPromptsHereOnSettingsThatMovedOnAppliesTheTaskAndLeavesTheRepository(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	ask := a.proposePush("61", a.startOwn("61"))
	if _, err := a.store().SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: shopWeb, Text: specFonts, By: "Ken", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	path := "/inbox/tasks/61/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	moved := "Applied v2 here. The settings of example-org/shop-web moved on to version 1 meanwhile, so they were left as they are. Set what prompts start with on Repositories."
	a.do(req{method: http.MethodPost, path: path, person: "Mia", form: url.Values{"pick": {allowPrompts}}, headers: map[string]string{"HX-Request": "true"}}).
		has(t, http.StatusOK, moved+" Moved to Done.")
	if got := a.loadTask("61"); got.SpecVersion != 2 || !slices.Contains(got.Grant(shopWeb), domain.ForgePush) {
		t.Errorf("the task is at spec v%d with %v on shop-web, want v2 with push", got.SpecVersion, got.Grant(shopWeb))
	}
	if v, prompts := a.promptsStartWith(); v.N != 1 || v.Text != specFonts || prompts != nil {
		t.Errorf("shop-web's settings v%d start prompts with %v, want Ken's v1 unchanged:\n%s", v.N, prompts, v.Text)
	}
	a.do(get("Mia", "/inbox?list=done")).has(t, http.StatusOK, "You applied: Push the fix")
}

func TestAllowForPromptsHereIsNotOfferedForAccessOnAnotherRepositoryAndIsRefusedThere(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	if _, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1)}); isErr {
		t.Fatal("the proposal was refused")
	}
	a.do(get("Mia", "/tasks/61")).lacks(t, allowPrompts, "Also lets every new prompt")
	a.do(get("Mia", "/inbox")).lacks(t, allowPrompts)
	ask := a.taskSpecAsks("61")[0]
	a.answerAsk("61", ask.ID, allowPrompts).has(t, http.StatusConflict, "own repository")
	if got := a.loadTask("61"); got.SpecVersion != 1 || got.Grant(docsSite) != nil {
		t.Errorf("a refused press moved the task to spec v%d with docs %v", got.SpecVersion, got.Grant(docsSite))
	}
	if v, _ := a.promptsStartWith(); v.N != 0 {
		t.Errorf("a refused press saved shop-web's settings v%d", v.N)
	}
	if asks := a.taskSpecAsks("61"); asks[0].Answer != "" {
		t.Errorf("a refused press answered the ask %q", asks[0].Answer)
	}
}

func TestAllowForPromptsHereIsNotOfferedOnASavedTasksProposal(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.seed(fromSavedSpec(seeded("45", 1, domain.Running, "Mia"), "pr-evidence"))
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/pr-evidence.yaml", Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	pushed := strings.Replace(evidenceSpec, "[read]", "[read, push]", 1)
	if text, isErr := a.propose("45", map[string]any{"why": "Push the fix", "task_spec": pushed}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	a.do(get("Mia", "/tasks/45")).has(t, http.StatusOK, `data-answer="Apply"`)
	a.do(get("Mia", "/tasks/45")).lacks(t, allowPrompts)
	a.answerAsk("45", a.taskSpecAsks("45")[0].ID, allowPrompts).has(t, http.StatusConflict)
}
