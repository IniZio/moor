package task_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskAPersonStartedWaitsOnItsAskForGoodAndRunsOnTheAnswer(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	if got := h.get(id); got.State != domain.Waiting || !got.Deadline.IsZero() {
		t.Fatalf("task = %+v, want waiting with no deadline", got)
	}
	n := len(h.mem.Events(id))
	h.ok(h.svc.Asked(h.ctx(), id))
	h.ok(h.svc.Steer(h.ctx(), id))
	h.advance(30 * 24 * time.Hour)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if len(h.mem.Events(id)) != n || h.get(id).State != domain.Waiting {
		t.Fatalf("a repeated ask, a typed line or a month moved the waiting task: %s", h.get(id).State)
	}
	h.ok(h.svc.Answered(h.ctx(), id, "Mia", 0))
	if got := h.get(id); got.State != domain.Running || got.Deadline != h.clock.Now().Add(cfg.TimeLimit) {
		t.Fatalf("task = %+v, want running with its limit started again", got)
	}
	if d := lastState(h, id); d.From != "waiting" || d.Reason != "answered by Mia" {
		t.Fatalf("state row = %+v", d)
	}
}

func TestAnAskOfATaskAnEventStartedExpiresUnanswered(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Evented, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.advance(cfg.AskExpiry - time.Second)
	if h.ok(h.svc.TimeLimit(h.ctx(), id)); h.get(id).State != domain.Waiting {
		t.Fatalf("the ask expired early: %s", h.get(id).State)
	}
	h.advance(time.Second)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	got := h.get(id)
	if got.State != domain.Unanswered || got.Failure != "nobody answered the ask in time" || !got.Ended() {
		t.Fatalf("task = %+v, want unanswered and ended", got)
	}
	if _, err := h.svc.Answered(h.ctx(), id, "Mia", 0); err == nil {
		t.Fatal("an answer after the expiry moved the task")
	}
	if _, err := h.svc.Answered(h.ctx(), id, "Mia", 1); err == nil {
		t.Fatal("an answer after the expiry was taken while another ask stays open")
	}
}

func TestATaskWaitsUntilItsLastOpenAskIsAnswered(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	n := len(h.mem.Events(id))
	h.ok(h.svc.Answered(h.ctx(), id, "Mia", 1))
	if len(h.mem.Events(id)) != n || h.get(id).State != domain.Waiting {
		t.Fatalf("an answer with another ask open moved the task to %s", h.get(id).State)
	}
	h.ok(h.svc.Answered(h.ctx(), id, "Ann", 0))
	if d := lastState(h, id); h.get(id).State != domain.Running || d.Reason != "answered by Ann" {
		t.Fatalf("after the last answer: %s, %+v", h.get(id).State, d)
	}
}
