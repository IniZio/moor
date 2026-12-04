package task_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func (h *harness) sweep(id domain.TaskID) domain.State {
	h.t.Helper()
	if _, err := h.svc.TimeLimit(h.ctx(), id); err != nil && !refused(err) {
		h.t.Fatal(err)
	}
	return h.get(id).State
}

func TestAFreePromptWhoseCleanTurnEndsWithNothingPublishedIsDoneAfterItsIdleTime(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.turnEnded(id, 1)
	h.advance(domain.IdleDone - time.Second)
	if got := h.sweep(id); got != domain.Running {
		t.Fatalf("before the idle time: %s, want running", got)
	}
	h.advance(time.Second)
	if got := h.sweep(id); got != domain.Done {
		t.Fatalf("at the idle time: %s, want done", got)
	}
	if d := lastState(h, id); d.From != "running" || d.Reason != domain.ReasonIdleDone {
		t.Fatalf("state row = %+v", d)
	}
	if got := h.get(id); got.Failure != "" || got.KeepUntil != h.clock.Now().Add(cfg.KeepWindow) {
		t.Fatalf("task = %+v, want done with its keep window started", got)
	}
}

func TestAWorkingLineAfterACleanTurnEndStartsTheIdleTimeAgain(t *testing.T) {
	h := newHarness(t)
	long := cfg
	long.TimeLimit = 4 * time.Hour
	h.svc = task.New(h.mem, h.clock, long)
	id := h.reach(domain.Plain, domain.Running)
	h.turnEnded(id, 1)
	h.advance(20 * time.Minute)
	h.ok(h.report(id, task.Report{Kind: task.Working}))
	h.advance(20 * time.Minute)
	if got := h.sweep(id); got != domain.Running {
		t.Fatalf("an agent woken again: %s, want running", got)
	}
	h.turnEnded(id, 2)
	h.advance(domain.IdleDone)
	if got := h.sweep(id); got != domain.Done {
		t.Fatalf("after the second turn's idle time: %s, want done", got)
	}
}

func TestASpecTaskWhoseCleanTurnEndsWithNothingPublishedKeepsWaiting(t *testing.T) {
	for _, flow := range []domain.Flow{domain.Evented, domain.Answering} {
		h := newHarness(t)
		id := h.reach(flow, domain.Running)
		h.turnEnded(id, 1)
		h.advance(domain.IdleDone)
		if got := h.sweep(id); got != domain.Running {
			t.Errorf("%s: %s, want running", flow, got)
		}
	}
}
