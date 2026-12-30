package store

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// An ask stored answered is answered from its first write: no read of open asks, and no claim of notices, ever finds it
// open, so it moves no task to Needs you and reaches no Inbox or push as a question. A second add under its key finds it.
func TestAnAskAddedAnsweredIsNeverOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	createTask(t, s, "t1")
	by := domain.ServicePerson("preparer")
	line := "Prepare of forge.example/acme/shop ended: ready"
	in := domain.Ask{
		Task: "t1", Key: "prepare-ended@p1", Kind: domain.AskQuestion, From: by, Text: line,
		Answered: true, Answer: "ended", By: by, Decision: line, Delivery: domain.AnswerDue,
	}
	got, err := s.AddAsk(ctx, in)
	if err != nil || !got.Answered || got.Answer != "ended" || got.By != by || got.Decision != line || got.Delivery != domain.AnswerDue || got.AnsweredAt.IsZero() {
		t.Fatalf("the stored ask %+v %v, want it answered ended by %s with the line due to be typed", got, err, by)
	}
	if open, err := s.OpenAsks(ctx, []domain.TaskID{"t1"}); err != nil || len(open) != 0 {
		t.Errorf("open asks %+v %v, want none", open, err)
	}
	notices, err := s.ClaimNotices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(notices, func(n domain.Notice) bool { return n.Ask != nil && n.Ask.Open() }); i >= 0 {
		t.Errorf("a notice of an open ask %+v, want the ask answered", *notices[i].Ask)
	}
	again, err := s.AddAsk(ctx, domain.Ask{Task: "t1", Key: in.Key, Kind: domain.AskQuestion, From: by, Text: "other"})
	if err != nil || again.ID != got.ID || !again.Answered || again.Text != line {
		t.Errorf("a second add %+v %v, want the first, answered", again, err)
	}
}
