package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// storedAsk is task id's ask as the store keeps it, which the delivery types.
func (a *app) storedAsk(id string, ask int64) domain.Ask {
	a.t.Helper()
	list, err := a.store().Asks(context.Background(), domain.TaskID(id))
	if err != nil {
		a.t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.ID == ask })
	if i < 0 {
		a.t.Fatalf("no ask %d of %s", ask, id)
	}
	return list[i]
}

// owed tells whether an answer is kept to be typed to the agent: due, or failed until a person sends it again, as on
// this rig, which has no terminal.
func owed(d domain.AnswerDelivery) bool {
	return d == domain.AnswerDue || d == domain.AnswerUndelivered
}

// proposeDocsOn has task id, running its own spec, propose reading docs-site, and gives the ask.
func (a *app) proposeDocsOn(id string) taskSpecAsk {
	a.t.Helper()
	v1 := a.startOwn(id)
	if _, isErr := a.propose(id, map[string]any{"why": "Read the docs", "task_spec": withDocs(a.t, v1)}); isErr {
		a.t.Fatal("the proposal was refused")
	}
	return a.taskSpecAsks(id)[0]
}

func TestAnOpenTaskSpecProposalAloneHoldsTheTaskWaitingAndItsApplyIsTypedWithTheAccess(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	ask := a.proposeDocsOn("61")
	if s := a.loadTask("61").State; s != domain.Waiting {
		t.Fatalf("with only the proposal open the task is %s, want waiting", s)
	}
	a.answerAsk("61", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	got := a.storedAsk("61", ask.ID)
	want := fmt.Sprintf("moor answer to ask %d: Applied: this task's spec is now v2, and this run has its access now: Adds read on example-org/docs-site. "+
		"Call forge_clone for example-org/docs-site to check it out at /workspace/docs-site.", ask.ID)
	if line := got.AnswerLine(); line != want || !owed(got.Delivery) {
		t.Errorf("typed %q (delivery %q), want %q owed to the agent", line, got.Delivery, want)
	}
	if s := a.loadTask("61").State; s != domain.Running {
		t.Errorf("after the Apply the task is %s, want running", s)
	}
}

func TestADroppedTaskSpecProposalIsTypedAsNothingChanged(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	ask := a.proposeDocsOn("61")
	a.answerAsk("61", ask.ID, "Drop").has(t, http.StatusOK, `"answer":"Drop"`)
	got := a.storedAsk("61", ask.ID)
	want := fmt.Sprintf("moor answer to ask %d: Dropped: a person dropped your proposal, so this task's spec stays as it was and nothing changed.", ask.ID)
	if line := got.AnswerLine(); line != want || !owed(got.Delivery) {
		t.Errorf("typed %q (delivery %q), want %q owed to the agent", line, got.Delivery, want)
	}
	if s := a.loadTask("61").State; s != domain.Running {
		t.Errorf("after the Drop the task is %s, want running", s)
	}
}

func TestAnApplyThatFailsTypesNothingToTheAgent(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	path := r.proposeDocs(r.as(ana))
	r.as(ana).call(apply(path)).has(t, http.StatusConflict, "which you cannot grant")
	if got := r.storedAsk("61", 1); got.Answered || got.Delivery != domain.AnswerInCall {
		t.Errorf("an Apply the applier could not grant left %+v", got)
	}
	if s := r.loadTask("61").State; s != domain.Waiting {
		t.Errorf("after a refused Apply the task is %s, want it still waiting", s)
	}

	a, _ := accessApp(t)
	ask := a.proposeDocsOn("62")
	if _, err := a.service().Cancel(context.Background(), "62"); err != nil {
		t.Fatal(err)
	}
	a.answerAsk("62", ask.ID, "Apply").has(t, http.StatusConflict, "so its spec takes no change")
	if got := a.storedAsk("62", ask.ID); got.Answered || got.Delivery != domain.AnswerInCall {
		t.Errorf("an Apply on an ended task left %+v", got)
	}
}

func TestADecidedRepoSpecProposalIsTypedToTheAgentAndRunsTheTask(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "s1", "Allow fonts.example.com", specFonts)
	a.answerSpec("41", ask, "Apply").has(t, http.StatusOK)
	got := a.storedAsk("41", ask.ID)
	want := fmt.Sprintf("moor answer to ask %d: Applied: the repository spec is now v2.", ask.ID)
	if line := got.AnswerLine(); line != want || !owed(got.Delivery) {
		t.Errorf("typed %q (delivery %q), want %q owed to the agent", line, got.Delivery, want)
	}
	if s := a.loadTask("41").State; s != domain.Running {
		t.Errorf("after the Apply the task is %s, want running", s)
	}
}
