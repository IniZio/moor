package main

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A task's own spec: the first Apply saves v2 and moves the task, its answer is lost, and the Apply after it is
// recorded applied, saves nothing again, and the task holds the access.
func TestAnApplyOfAnOwnSpecAfterASavedApplyWhoseAnswerFailedIsRecorded(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	own := a.startOwn("61")
	if text, isErr := a.propose("61", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, own)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	ask := a.taskSpecAsks("61")[0]
	a.applyAnswerLost("task_specs", "61", ask.ID)
	a.answerAsk("61", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	v, err := a.store().LatestTaskSpec(context.Background(), domain.OwnSpecFile("61"))
	if got := a.loadTask("61"); err != nil || v.N != 2 || got.SpecVersion != 2 || !slices.Equal(got.Grant(docsSite), []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("own spec v%d (%v), task on v%d with docs-site %v; want v2 held with docs-site read", v.N, err, got.SpecVersion, got.Grant(docsSite))
	}
}

// Repository settings: the first Apply saves v2, its answer is lost, and the Apply after it is recorded applied and
// saves nothing again.
func TestAnApplyOfRepositorySettingsAfterASavedApplyWhoseAnswerFailedIsRecorded(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "Allow fonts.example.com", specFonts)
	a.applyAnswerLost("repo_specs", "41", ask.ID)
	a.answerAsk("41", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	if v, err := a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(shopWeb)); err != nil || v.N != 2 || v.Text != specFonts {
		t.Errorf("repository settings v%d %q (%v), want v2 with the proposed text", v.N, v.Text, err)
	}
}

// Organisation settings: the first Apply saves v3, its answer is lost, and the Apply after it is recorded applied and
// saves nothing again.
func TestAnApplyOfOrganisationSettingsAfterASavedApplyWhoseAnswerFailedIsRecorded(t *testing.T) {
	t.Parallel()
	s := newSettingsRig(t)
	ask := s.proposeFor("25", domain.Waiting, 2, s.proposed)
	s.answerLost("settings_documents", ask.ID, func() reply { return s.decideFor(s.ana, ask, domain.ApplyAnswer) }).has(t, http.StatusConflict, "the answer was not recorded")
	s.decideFor(s.ana, ask, domain.ApplyAnswer).has(t, http.StatusOK, "Applied.")
	if got := s.current(); got.Version != 3 || got.Text != s.proposed {
		t.Errorf("the settings are v%d, want v3 holding the proposal's text", got.Version)
	}
}
