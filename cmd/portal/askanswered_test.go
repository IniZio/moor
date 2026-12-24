package main

import (
	"context"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// nothingTyped is what the person's agent reads of an answer that no terminal takes.
const nothingTyped = "Nothing is typed to the agent.\n"

// answerText calls ask_answer as the bearer's agent and gives the text it reads, which must not be an error.
func (a *app) answerText(token string, task domain.TaskID, ask int64, answer string) string {
	a.t.Helper()
	text, isErr := toolText(a.t, a.do(personCall(token, "ask_answer", map[string]any{"task": string(task), "ask": ask, "answer": answer})))
	if isErr {
		a.t.Fatalf("ask_answer refused: %q", text)
	}
	return text
}

func TestAnAnswerToARepoSpecProposalOfAnEndedTaskIsToldAsTypedToNoOne(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	mia := r.as(ana)
	ask := r.proposedSpec("21", "Allow fonts.example.com", specFonts)
	if _, err := r.service().Cancel(context.Background(), "21"); err != nil {
		t.Fatal(err)
	}
	n := strconv.FormatInt(ask.ID, 10)
	if got, want := r.answerText(mia.session(), "21", ask.ID, "Apply"), "ask "+n+" answered: Apply\n"+nothingTyped; got != want {
		t.Errorf("a person applies after the task ended: %q, want %q", got, want)
	}
	if got := r.storedAsk("21", ask.ID); !got.Answered || got.Delivery != domain.AnswerInCall {
		t.Errorf("the stored ask %+v, want it answered with nothing owed to the agent", got)
	}
}

// An ask of a desk image older than the ask tool, kept with no delivery, whose waiting call is gone with its route.
func TestAnAnswerToAnAskOfAnOlderDeskImageIsToldAsTypedToNoOne(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	mia := r.as(ana)
	ask, err := r.store().AddAsk(context.Background(), domain.Ask{Task: "21", Key: "7c0e6c6e-0f9f-4a43-8f43-5d2c5a3bd0aa", Kind: domain.AskQuestion, Text: "Which branch?", Options: []string{"main", "next"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.service().Asked(context.Background(), "21"); err != nil {
		t.Fatal(err)
	}
	n := strconv.FormatInt(ask.ID, 10)
	if got, want := r.answerText(mia.session(), "21", ask.ID, "main"), "ask "+n+" answered: main\n"+nothingTyped; got != want {
		t.Errorf("a person answers: %q, want %q", got, want)
	}
}

func TestAnAnswerToAHeldOutRevertIsToldAsTypedToNoOne(t *testing.T) {
	t.Parallel()
	r := mergeProposal(t)
	a := r.lose()
	n := strconv.FormatInt(a.ID, 10)
	if got, want := r.app.answerText(r.as(homeWriter).session(), r.task, a.ID, "Keep the change"), "ask "+n+" answered: Keep the change\n"+nothingTyped; got != want {
		t.Errorf("a person keeps the change: %q, want %q", got, want)
	}
}
