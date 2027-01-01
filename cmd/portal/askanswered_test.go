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
