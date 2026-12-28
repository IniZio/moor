package task_test

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// held counts what NotifyHeld and NotifyMoved were told of a task.
type held struct{ held, moved []domain.State }

func (h *harness) watch() *held {
	seen := &held{}
	h.svc.NotifyHeld(func(_ context.Context, t domain.Task) { seen.held = append(seen.held, t.State) })
	h.svc.NotifyMoved(func(_ context.Context, t domain.Task, _ domain.State) { seen.moved = append(seen.moved, t.State) })
	return seen
}

// A task that gives up its slot, or meets its model host's usage limit, moves between no states, so a thread's line hears
// of it from NotifyHeld, once for each change and never for a limit heard again.
func TestNotifyHeldTellsAGivenUpSlotAndEachChangeOfAUsageLimit(t *testing.T) {
	h := newHarness(t)
	seen := h.watch()
	id := h.reach(domain.Plain, domain.Running)
	moved := len(seen.moved)
	limit := task.Limit{Host: "api.anthropic.com", Until: h.clock.Now().Add(time.Hour)}
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, limit))
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, limit))
	if len(seen.held) != 1 {
		t.Fatalf("told %d times of a limit heard twice, want once", len(seen.held))
	}
	limit.Until = limit.Until.Add(time.Hour)
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, limit))
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, task.Limit{Cleared: true}))
	if len(seen.held) != 3 {
		t.Fatalf("told %d times of a limit that began, moved and cleared, want 3", len(seen.held))
	}
	h.ok(h.svc.Asked(h.ctx(), id))
	h.turn(id, 1)
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); !got.GaveUpSlot() || len(seen.held) != 4 || seen.held[3] != domain.Waiting {
		t.Errorf("task %+v, told %v, want a fourth tell of the waiting task that gave up its slot", got, seen.held)
	}
	if len(seen.moved) == moved {
		t.Fatal("the ask moved the task to waiting and NotifyMoved was not told")
	}
}

// A slot given back moves the task, so NotifyMoved tells it and NotifyHeld does not tell it twice.
func TestNotifyHeldLeavesAMoveToNotifyMoved(t *testing.T) {
	h := newHarness(t)
	id := h.parked()
	seen := h.watch()
	h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.SlotBack, Run: h.get(id).Run}))
	if got := h.get(id); got.State != domain.Running || len(seen.held) != 0 || len(seen.moved) != 1 {
		t.Errorf("task %s, held told %v, moved told %v, want it running, one move and no hold", got.State, seen.held, seen.moved)
	}
}
