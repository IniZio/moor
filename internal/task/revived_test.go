package task_test

import (
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestARevivedTaskIsNotedOnceAndOneThatRestedOnItsSlotGivesItUp(t *testing.T) {
	h := newHarness(t)
	asking := h.waitingOnAsk(domain.Plain)
	h.ok(h.report(asking, task.Report{Kind: task.Revived}))
	h.ok(h.report(asking, task.Report{Kind: task.Revived}))
	rested := domain.NoteText(domain.PhaseRevived, domain.RevivedWords(h.get(asking).Harness, false))
	if got := h.get(asking); got.Awaits != domain.AwaitsParked || h.notes(asking, rested) != 1 {
		t.Errorf("a waiting task awaits %q with %d revived notes, want its slot given up and one note", got.Awaits, h.notes(asking, rested))
	}
	working := h.reach(domain.Plain, domain.Running)
	h.ok(h.report(working, task.Report{Kind: task.Revived}))
	cut := domain.NoteText(domain.PhaseRevived, domain.RevivedWords(h.get(working).Harness, true))
	if got := h.get(working); got.State != domain.Running || h.notes(working, cut) != 1 {
		t.Errorf("a running task is %s with %d revived notes", got.State, h.notes(working, cut))
	}
	h.advance(domain.ReviveAgainWithin + time.Minute)
	h.ok(h.report(working, task.Report{Kind: task.Revived}))
	if n := h.notes(working, cut); n != 2 {
		t.Errorf("%d revived notes after a second revive past the window, want 2", n)
	}
	done := h.reach(domain.Plain, domain.Done)
	if _, err := h.report(done, task.Report{Kind: task.Revived}); !errors.Is(err, domain.ErrRefused) {
		t.Errorf("a revive of a done task: %v, want it refused", err)
	}
}
