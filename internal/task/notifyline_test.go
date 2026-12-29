package task_test

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// told counts what NotifyLine and NotifyMoved were told of a task.
type told struct{ line, moved []domain.State }

func (h *harness) watch() *told {
	seen := &told{}
	h.svc.NotifyLine(func(_ context.Context, t domain.Task) { seen.line = append(seen.line, t.State) })
	h.svc.NotifyMoved(func(_ context.Context, t domain.Task, _ domain.State) { seen.moved = append(seen.moved, t.State) })
	return seen
}

// A thread's line hears of each change of its words: a usage limit that began, moved or cleared, never one heard again;
// a move; a slot given up; and nothing of a write that leaves its words, as a turn's end while the task waits for a person.
func TestNotifyLineTellsEachChangeOfTheLinesWords(t *testing.T) {
	h := newHarness(t)
	seen := h.watch()
	id := h.reach(domain.Plain, domain.Running)
	start := len(seen.line)
	limit := task.Limit{Host: "api.anthropic.com", Until: h.clock.Now().Add(time.Hour)}
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, limit))
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, limit))
	if n := len(seen.line) - start; n != 1 {
		t.Fatalf("told %d times of a limit heard twice, want once", n)
	}
	limit.Until = limit.Until.Add(time.Hour)
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, limit))
	h.ok(h.svc.ModelLimit(h.ctx(), h.mem, id, task.Limit{Cleared: true}))
	if n := len(seen.line) - start; n != 3 {
		t.Fatalf("told %d times of a limit that began, moved and cleared, want 3", n)
	}
	h.ok(h.svc.Asked(h.ctx(), id))
	asked := len(seen.line)
	h.turn(id, 1)
	if len(seen.line) != asked || asked-start != 4 {
		t.Fatalf("told %d times after the ask and %d after its turn's end, want the ask once and nothing for the turn", asked-start, len(seen.line)-start)
	}
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); !got.GaveUpSlot() || len(seen.line)-start != 5 || seen.line[len(seen.line)-1] != domain.Waiting {
		t.Errorf("task %+v, told %v, want a fifth tell of the waiting task that gave up its slot", got, seen.line)
	}
}

// A Box that starts adds the thread's Screen link without changing its words, so the line hears of it; a Box that only
// moves on, or stops, adds nothing the line shows.
func TestNotifyLineTellsABoxThatStarts(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	seen := h.watch()
	h.ok(h.report(id, task.Report{Kind: task.BoxMoved, Box: domain.BoxStarting}))
	if len(seen.line) != 1 {
		t.Fatalf("told %d times of a Box that started, want once", len(seen.line))
	}
	h.ok(h.report(id, task.Report{Kind: task.BoxMoved, Box: domain.BoxReady}))
	h.ok(h.report(id, task.Report{Kind: task.BoxMoved, Box: domain.BoxStopped}))
	if len(seen.line) != 1 {
		t.Errorf("told %d times after the Box was ready and stopped, want still once", len(seen.line))
	}
}

// An answer to a parked task changes what it waits for and moves it between no states: the line hears of it, and of
// the slot given back after, which NotifyMoved tells once.
func TestNotifyLineTellsAnAnswerThatMovesNoState(t *testing.T) {
	h := newHarness(t)
	id := h.parked()
	seen := h.watch()
	h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
	if got := h.get(id); got.Awaits != domain.AwaitsSlot || len(seen.line) != 1 || len(seen.moved) != 0 {
		t.Fatalf("task awaits %q, line told %v, moved told %v, want it waiting for its slot, one line tell and no move", got.Awaits, seen.line, seen.moved)
	}
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.SlotBack, Run: h.get(id).Run}))
	if got := h.get(id); got.State != domain.Running || len(seen.line) != 2 || len(seen.moved) != 1 {
		t.Errorf("task %s, line told %v, moved told %v, want it running, two line tells and one move", got.State, seen.line, seen.moved)
	}
}

// A Box of a task that gave up its slot goes from asleep to stopped while the task moves nowhere, and the line says its
// Boxes are stopped from then on, so it hears of that stop once. A done task's line says done whatever its Box does.
func TestNotifyLineTellsAStopOfAParkedTasksBox(t *testing.T) {
	h := newHarness(t)
	id := h.parked()
	h.ok(h.report(id, task.Report{Kind: task.BoxMoved, Box: domain.BoxReady}))
	seen := h.watch()
	h.ok(h.report(id, task.Report{Kind: task.BoxMoved, Box: domain.BoxAsleep}))
	if len(seen.line) != 0 {
		t.Fatalf("told %d times of a Box that fell asleep, want none: the line says the same", len(seen.line))
	}
	h.ok(h.report(id, task.Report{Kind: task.BoxMoved, Box: domain.BoxStopped}))
	if got := h.get(id); len(seen.line) != 1 || seen.line[0] != domain.Waiting || !got.HoldsNoSlot() {
		t.Fatalf("task %s, told %v of the stop, want the one tell of the parked task", got.State, seen.line)
	}
	done := h.reach(domain.Plain, domain.Done)
	before := len(seen.line)
	h.ok(h.report(done, task.Report{Kind: task.BoxMoved, Box: domain.BoxStopped}))
	if len(seen.line) != before {
		t.Errorf("told %d times of a done task's Box that stopped, want none", len(seen.line)-before)
	}
}
