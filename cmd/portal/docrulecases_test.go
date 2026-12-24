package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var hiddenNote = "# note" + string(rune(0x202e)) + "\n"

var ownPromptEdit = map[string]any{"why": "w", "target": "task_spec", "edits": []map[string]any{{"key": "prompt", "value": "Look twice"}}}

// ownSpecN is the newest stored version of the task's own spec, or -1 when none is stored.
func (a *app) ownSpecN(id string) int {
	v, err := a.store().LatestTaskSpec(context.Background(), domain.OwnSpecFile(domain.TaskID(id)))
	if err != nil {
		return -1
	}
	return v.N
}

func TestAProposalOfATaskThatWaitsForItsStartedTasksIsRefusedForEitherDocumentAndStoresNoVersion(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	w := seeded("47", 1, domain.Waiting, "Mia")
	w.Awaits = domain.AwaitsStarted
	a.seed(w)
	a.saveSpec(shopWeb, 0, specV1)
	for _, args := range []map[string]any{ownPromptEdit, {"why": "w", "target": "repo_spec", "text": specFonts}} {
		text, isErr := a.propose("47", args)
		got, _ := a.store().Asks(context.Background(), "47")
		if !isErr || len(got) != 0 || a.ownSpecN("47") > 0 || !strings.Contains(text, domain.StartsEndedPrefix) {
			t.Errorf("%s: error %v, %q, %d asks, own spec v%d; want refused for the wait and nothing stored", args["target"], isErr, text, len(got), a.ownSpecN("47"))
		}
	}
}

func TestAProposalOfATaskATryMeasuresWhoseOwnSpecIsAtVersion0IsKeptAndStoresNoVersion(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	tk := seeded("44", 1, domain.Running, "Mia")
	tk.ArmRun = "t1"
	a.seed(tk)
	text, isErr := a.propose("44", ownPromptEdit)
	kept, _ := a.store().KeptProposals(context.Background(), "44")
	if isErr || text != keptSentence || len(kept) != 1 || a.ownSpecN("44") > 0 {
		t.Errorf("error %v, %q, kept %d, own spec v%d; want kept once and no version stored", isErr, text, len(kept), a.ownSpecN("44"))
	}
}

func TestAProposalOfATaskATryMeasuresThatAServiceStartedIsNeverRefusedForNobodyForEitherDocument(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	tk := seeded("44", 1, domain.Running, string(domain.ServicePerson("nightly")))
	tk.ArmRun = "t1"
	a.seed(tk)
	for _, args := range []map[string]any{ownPromptEdit, {"why": "w", "target": "repo_spec", "text": "hosts:\n  - a.example.com\n"}} {
		if text, isErr := a.propose("44", args); isErr || text != keptSentence {
			t.Errorf("%s: error %v, %q, want %q", args["target"], isErr, text, keptSentence)
		}
	}
}

func TestTheSameProposalOfAnOwnSpecAtVersion0TwiceIsOneAsk(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	for i := range 2 {
		if text, isErr := a.propose("41", ownPromptEdit); isErr {
			t.Fatalf("call %d: %q", i+1, text)
		}
	}
	if got, err := a.store().Asks(context.Background(), "41"); err != nil || len(got) != 1 {
		t.Errorf("asks %+v (%v), want one", got, err)
	}
}

func TestARefusedFirstProposalOfAnOwnSpecAtVersion0StoresNoVersion(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	row := a.loadTask("41")
	v0 := domain.OwnSpecText(domain.OwnSpecForm{Prompt: row.Prompt, ReviewPrompt: row.ReviewPrompt, Harness: row.Harness, Forge: domain.GrantsOf(row.Repos, row.Repo)})
	text, isErr := a.propose("41", map[string]any{"why": "w", "target": "task_spec", "text": v0 + hiddenNote})
	if !isErr || !strings.HasPrefix(text, hiddenLineWords) || a.ownSpecN("41") > 0 {
		t.Errorf("error %v, %q, own spec v%d; want the hidden refusal and no version stored", isErr, text, a.ownSpecN("41"))
	}
	a.hasNoAsks("41")
}

func TestAProposalOfATaskATryMeasuresWithAHiddenCharacterOnAnAddedLineIsRefusedForEitherDocumentAndKeepsNothing(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	a.seed(measuredBy("43"))
	a.saveTaskSpecs("tasks/pr-evidence.yaml", evidenceSpec)
	for _, args := range []map[string]any{
		{"why": "w", "target": "task_spec", "text": evidenceSpec + hiddenNote},
		{"why": "w", "target": "repo_spec", "text": specV1 + hiddenNote},
	} {
		if text, isErr := a.propose("43", args); !isErr || !strings.HasPrefix(text, hiddenLineWords) {
			t.Errorf("%s: error %v, %q, want the hidden refusal", args["target"], isErr, text)
		}
		a.keptNone("43")
	}
}

func TestAProposalOfATaskThatRunsADraftWithAHiddenCharacterOnAnAddedLineIsRefusedAndKeepsNothing(t *testing.T) {
	t.Parallel()
	r, arms := draftKeptRig(t, false)
	cand := string(arms["cand"].ID)
	draft := strings.Replace(strings.Replace(dependencySpec, "0 6 * * 1", draftCron, 1), "Check the dependencies.", draftBody, 1)
	text, isErr := r.app.propose(cand, map[string]any{"why": "w", "target": "task_spec", "text": draft + hiddenNote})
	if !isErr || !strings.HasPrefix(text, hiddenLineWords) {
		t.Errorf("error %v, %q, want the hidden refusal", isErr, text)
	}
	r.app.keptNone(cand)
	r.app.hasNoAsks(cand)
}

func TestATasksAgentThatAnswersUnderTheKeyItPostedAProposalUnderAsksAQuestionOfItsOwnAndTheProposalStaysOpen(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	a.proposedSpec("41", "s1", "Allow fonts.example.com", specSecrets)
	a.do(deskAnswer("41", a.taskToken("41"), "s1", "question", "Apply")).has(t, http.StatusOK, `"kind":"question"`, `"by":"terminal"`)
	if spec, err := a.store().LatestRepoSpec(context.Background(), shopWeb); err != nil || spec.N != 1 {
		t.Fatalf("repo spec v%d (%v), want v1 untouched", spec.N, err)
	}
	got := a.asksOf("41")
	if len(got) != 2 || got[0].Kind != "propose" || got[0].Answer != "" || got[0].RepoSpec == nil {
		t.Fatalf("asks %+v, want the proposal still open beside the question", got)
	}
}
