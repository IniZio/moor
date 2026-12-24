package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const savedEvidence = "tasks/pr-evidence.yaml"

// runsFromSavedEvidence seeds task id, which an event started from v1 of the saved task pr-evidence that Ken saved.
func (a *app) runsFromSavedEvidence(run domain.Task) {
	a.t.Helper()
	a.seed(fromSavedSpec(run, "pr-evidence"))
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: savedEvidence, Text: evidenceSpec, By: "Ken"}); err != nil {
		a.t.Fatal(err)
	}
}

func TestAProposalOnASavedTaskThatMovedOnGoesStaleAndTheApplyNamesTheNewestVersion(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.runsFromSavedEvidence(seeded("45", 5, domain.Running, "Kim"))
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	if text, isErr := a.propose("45", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, evidenceSpec)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	newer := strings.Replace(evidenceSpec, "Show evidence for", "Show the evidence for", 1)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: savedEvidence, Base: 1, Text: newer, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	ask := a.taskSpecAsks("45")[0]
	a.answerAsk("45", ask.ID, "Apply").has(t, http.StatusConflict, "stale, saved task "+savedEvidence+" moved on to v2")
	if asks := a.taskSpecAsks("45"); asks[0].Answer != domain.StaleAnswer {
		t.Errorf("ask %+v, want it stale", asks[0])
	}
	if v, err := a.store().LatestTaskSpec(context.Background(), savedEvidence); err != nil || v.N != 2 || v.Text != newer {
		t.Errorf("the saved task is v%d (%v), want Ken's v2 kept", v.N, err)
	}
}

func TestAProposalOnATasksStoredPromptThatMovedOnGoesStaleAndTheApplyNamesIt(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	if text, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	newer := v1 + "# newer\n"
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "task/61", Base: 1, Text: newer, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	ask := a.taskSpecAsks("61")[0]
	a.answerAsk("61", ask.ID, "Apply").has(t, http.StatusConflict, "stale, this task's stored prompt moved on to v2")
	if asks := a.taskSpecAsks("61"); asks[0].Answer != domain.StaleAnswer {
		t.Errorf("ask %+v, want it stale", asks[0])
	}
}

// revertOf adds the ask that puts file back to text, over version base, on the ended task id.
func (a *app) revertOf(id, file string, base int, text string) int64 {
	a.t.Helper()
	got, err := a.store().AddAsk(context.Background(), domain.Ask{
		Task: domain.TaskID(id), Key: "revert-" + id, Kind: domain.AskSpecRevert, Text: "Held-out lost: put " + file + " back?",
		Spec: &domain.SpecChange{File: file, Base: base, Text: text},
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return got.ID
}

// wantSpec fails unless file is at version n holding text.
func (a *app) wantSpec(file string, n int, text string) {
	a.t.Helper()
	if v, err := a.store().LatestTaskSpec(context.Background(), file); err != nil || v.N != n || v.Text != text {
		a.t.Errorf("%s is v%d (%v), want v%d holding the revert's text", file, v.N, err, n)
	}
}

// A proposal reopens its task, so only a revert, which a person decides after its task ended, reaches an Apply on one.
func TestTheApplyOfARevertOnAnEndedTaskSavesTheSavedTaskOrTheTasksOwnSpecAsItProposedTo(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.runsFromSavedEvidence(kept("45", domain.Done, time.Hour))
	own := a.publishedOwn("61")
	back := strings.Replace(evidenceSpec, "Show evidence for", "Show the evidence for", 1)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: savedEvidence, Base: 1, Text: back, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	saved, theirs := a.revertOf("45", savedEvidence, 2, evidenceSpec), a.revertOf("61", "task/61", 1, withDocs(t, own))
	a.answerAsk("45", saved, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	a.wantSpec(savedEvidence, 3, evidenceSpec)
	if v, err := a.store().LatestTaskSpec(context.Background(), "task/45"); err == nil && v.N != 0 {
		t.Errorf("the Apply on the saved task saved task/45 v%d, want no own spec", v.N)
	}
	if got := a.loadTask("45").SpecVersion; got != 1 {
		t.Errorf("the Apply on the saved task moved the ended task 45 to spec v%d, want it left at v1", got)
	}
	a.answerAsk("61", theirs, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	a.wantSpec("task/61", 2, withDocs(t, own))
	if got := a.loadTask("61").SpecVersion; got != 2 {
		t.Errorf("the Apply on its own spec left the ended task 61 at spec v%d, want v2", got)
	}
}
