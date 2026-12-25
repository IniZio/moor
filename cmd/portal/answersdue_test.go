package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// heldBy is a keyboard whose holder is each of its people in turn, the last one from then on.
type heldBy struct{ people []domain.Person }

func (h *heldBy) Holder(domain.TaskID) (domain.Person, string) {
	p := h.people[0]
	if len(h.people) > 1 {
		h.people = h.people[1:]
	}
	return p, string(p)
}

// typesTo is what answersDue types for Mia's answer while people hold the keyboard, and the ask it leaves.
func typesTo(t *testing.T, people ...domain.Person) ([]string, domain.Ask) {
	t.Helper()
	a := newApp(t).withRepos()
	id := domain.TaskID(runningPlain(t, a, ""))
	_, db := a.tasks()
	ctx := context.Background()
	ask, err := db.AddAsk(ctx, domain.Ask{Task: id, Key: "ask-1", Kind: domain.AskQuestion, Text: "Which?", Delivery: domain.AnswerDue})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AnswerAsk(ctx, id, ask.ID, "hello", "", "Mia"); err != nil {
		t.Fatal(err)
	}
	var typed []string
	n, err := answersDue(db, &heldBy{people})(ctx, id, func(_ int64, text string) error {
		typed = append(typed, text)
		return nil
	})
	if err != nil || n != 1 {
		t.Fatalf("%d answers due, %v; want one", n, err)
	}
	list, err := db.Asks(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return typed, list[0]
}

func TestAnAnswerDueWaitsWhileSomeoneElseHoldsTheKeyboard(t *testing.T) {
	t.Parallel()
	typed, ask := typesTo(t, "Ken")
	if len(typed) != 0 || ask.Delivery != domain.AnswerDue || !strings.Contains(ask.Undelivered, "when Ken lets go") {
		t.Errorf("typed %q and left %+v, want it due until Ken lets go", typed, ask)
	}
}

func TestAnAnswerDueIsTypedWhenNobodyElseHoldsTheKeyboard(t *testing.T) {
	t.Parallel()
	for name, people := range map[string][]domain.Person{
		"nobody": {""}, "the person who answered": {"Mia"}, "someone who just let go": {"Ken", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			typed, ask := typesTo(t, people...)
			if !slices.Equal(typed, []string{ask.AnswerLine()}) || ask.Delivery != domain.AnswerDelivered {
				t.Errorf("typed %q and left %+v, want the answer typed once", typed, ask)
			}
		})
	}
}
