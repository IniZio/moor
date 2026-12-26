package task_test

import (
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func named(digest, name string, ws ...domain.Withdrawal) task.PublishInput {
	return task.PublishInput{Output: name, Line: "l", EntryURL: "u", Digest: digest, Withdraw: ws}
}

func TestAnOutputBesideTheMainOneIsKeptAndPostsNothing(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	wantEffect(t, h.ok(h.svc.Publish(h.ctx(), id, named("d1", "report"))), task.Deliver, 1)
	side := h.ok(h.svc.Publish(h.ctx(), id, named("d2", "cases")))
	if len(side.Effects) != 0 || len(side.Events) != 1 || h.get(id).State != domain.Delivering {
		t.Fatalf("effects %+v, events %v, state %s", side.Effects, kinds(side.Events), h.get(id).State)
	}
	if got := publishedRow(t, h.mem.Events(id), 2); got.Output != "cases" || got.Rev != 1 {
		t.Errorf("row = %+v", got)
	}
	h.ok(h.svc.Delivered(h.ctx(), id, task.DeliveredInput{Target: "pr 7", ExternalID: "c1", Version: 1}))
	if h.get(id).State != domain.Done {
		t.Errorf("state = %s", h.get(id).State)
	}
}

func TestAReopenedTurnThatPublishesOnlyAnotherOutputSaysSoWhenItEnds(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Plain)
	h.advance(time.Hour)
	h.reopen(id)
	h.advance(time.Minute)
	h.ok(h.svc.Publish(h.ctx(), id, named("d2", "cases")))
	h.advance(time.Minute)
	h.turnEnded(id, 2)
	if got := h.get(id).State; got != domain.Done {
		t.Fatalf("state = %s, want done", got)
	}
	if d := lastState(h, id); d.Reason != domain.ReasonAnsweredNewOutput {
		t.Fatalf("reason = %q, want %q", d.Reason, domain.ReasonAnsweredNewOutput)
	}
}

func TestAnOutputPublishedBeforeTheLastTurnEndedIsNotNewToTheNextTurn(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, named("d1", "report")))
	h.ok(h.svc.Publish(h.ctx(), id, named("d2", "cases")))
	h.advance(time.Minute)
	h.turnEnded(id, 1)
	h.advance(time.Hour)
	h.reopen(id)
	h.advance(time.Minute)
	h.turnEnded(id, 2)
	if got := h.get(id).State; got != domain.Done {
		t.Fatalf("state = %s, want done", got)
	}
	if d := lastState(h, id); d.Reason != domain.ReasonAnsweredInSession {
		t.Fatalf("reason = %q, want %q", d.Reason, domain.ReasonAnsweredInSession)
	}
}

func TestAnOutputBesideTheMainOneIsNoSecondPublishOfAReview(t *testing.T) {
	h := newHarness(t)
	in := h.evIn(h.id("ev"), "acme/app#7", "abc")
	in.ReviewPrompt = "Check it."
	h.ok(h.svc.StartByEvent(h.ctx(), in))
	h.ok(h.svc.Report(h.ctx(), in.ID, task.Report{Kind: task.SlotTaken, Runner: "r1"}))
	h.ok(h.svc.Report(h.ctx(), in.ID, task.Report{Kind: task.PartsUp, Run: 1}))
	wantEffect(t, h.ok(h.svc.Publish(h.ctx(), in.ID, named("d1", ""))), task.SendReviewTurn, 1)
	h.ok(h.svc.Publish(h.ctx(), in.ID, named("d2", "cases")))
	if got := h.ok(h.svc.ReviewTurn(h.ctx(), in.ID)); h.get(in.ID).State != domain.Running || len(got.Effects) != 1 {
		t.Fatalf("state %s, review effects %+v", h.get(in.ID).State, got.Effects)
	}
	wantEffect(t, h.ok(h.svc.Publish(h.ctx(), in.ID, named("d3", ""))), task.Deliver, 3)
}

func TestAVersionIsWithdrawnOnlyByItsOwnOutput(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, named("d1", "report")))
	w := domain.Withdrawal{Version: 1, Reason: "it showed a token"}
	if _, err := h.svc.Publish(h.ctx(), id, named("d2", "cases", w)); !errors.Is(err, task.ErrBadInput) {
		t.Errorf("cases withdrew the report: %v", err)
	}
	h.ok(h.svc.Publish(h.ctx(), id, named("d3", "REPORT", w)))
	if vs, _ := h.mem.Versions(h.ctx(), id); len(vs) != 2 || vs[1].Output != "report" || vs[0].WithdrawnBy != 2 {
		t.Errorf("versions = %+v", vs)
	}
}

func TestAPublishWithABadOutputNameIsRefused(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	if _, err := h.svc.Publish(h.ctx(), id, named("d1", "a/b")); !errors.Is(err, task.ErrBadInput) {
		t.Errorf("err = %v", err)
	}
}
