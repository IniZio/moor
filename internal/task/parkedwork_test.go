package task_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// wakeNotes counts the rows of task id that say its agent began a turn by itself while it held no slot.
func (h *harness) wakeNotes(id domain.TaskID) int {
	want := domain.NoteText(domain.PhaseSlotAsked, domain.BeganByItself)
	n := 0
	for _, r := range h.mem.Events(id) {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil && d.Text == want {
			n++
		}
	}
	return n
}

// parkedIdle is a thread's task that idled after turn 1 until it gave up its slot.
func (h *harness) parkedIdle() domain.TaskID {
	h.t.Helper()
	id := h.idleThread()
	h.advance(domain.ParkAfter)
	h.sweep(id)
	if got := h.get(id); got.Awaits != domain.AwaitsIdleParked {
		h.t.Fatalf("task awaits %q ten idle minutes on, want it parked", got.Awaits)
	}
	return id
}

// parkedAsking is a thread's task whose agent asked, ended turn 1 and waited until it gave up its slot.
func (h *harness) parkedAsking() domain.TaskID {
	h.t.Helper()
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.turn(id, 1)
	h.advance(domain.ParkAfter)
	h.sweep(id)
	if got := h.get(id); got.Awaits != domain.AwaitsParked {
		h.t.Fatalf("asking task awaits %q ten minutes on, want it parked", got.Awaits)
	}
	return id
}

// slotBack gives task id its slot again.
func (h *harness) slotBack(id domain.TaskID) task.Outcome {
	h.t.Helper()
	return h.ok(h.report(id, task.Report{Kind: task.SlotBack}))
}

// An idle thread's task that gave up its slot, whose agent's session begins a turn by itself, asks for its slot as a
// message's wake does, with one row that says what woke it, however many turns it begins before the slot is back. With
// the slot back it runs, and the end of its turn idles it with its park time started again from that end.
func TestAParkedIdleThreadWhoseAgentBeganATurnByItselfTakesItsSlotForThatTurn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	h.works(id, 1)
	if got := h.get(id); !got.WantsSlot() || got.Awaits != domain.AwaitsWoken || h.wakeNotes(id) != 1 {
		t.Fatalf("after its agent began a turn: awaits %q, wants its slot %v, %d wake rows; want it woken, asking for its slot, one row", got.Awaits, got.WantsSlot(), h.wakeNotes(id))
	}
	h.turn(id, 2)
	h.works(id, 2)
	if got := h.get(id); !got.WantsSlot() || h.wakeNotes(id) != 1 {
		t.Fatalf("after a second turn it began before the slot is back: awaits %q, %d wake rows; want it asking still, one row", got.Awaits, h.wakeNotes(id))
	}
	h.slotBack(id)
	if got := h.get(id); got.State != domain.Running || h.lastReason(id) != domain.ReasonBeganByItselfSlotBack {
		t.Fatalf("with its slot back: %s for %q, want running for %q", got.State, h.lastReason(id), domain.ReasonBeganByItselfSlotBack)
	}
	h.advance(time.Minute)
	h.turn(id, 3)
	if got := h.get(id); h.idleHolding(id) != "" || !got.IdleUntil.Equal(h.clock.Now().Add(domain.ParkAfter)) {
		t.Fatalf("after that turn's end: %s, park at %v; want idle with its park time from the end", h.idleHolding(id), got.IdleUntil)
	}
}

// A task that gave up its slot while it waited for a person's answer, whose agent begins a turn by itself, asks for its
// slot and waits for the answer again once it has it. The end of that turn starts its park time again.
func TestAParkedAskingTaskWhoseAgentBeganATurnByItselfTakesItsSlotForThatTurn(t *testing.T) {
	t.Parallel()
	for name, park := range map[string]func(*harness) domain.TaskID{"thread": (*harness).parkedAsking, "free prompt": (*harness).parked} {
		h := newHarness(t)
		id := park(h)
		h.works(id, 1)
		if got := h.get(id); !got.WantsSlot() || !got.WaitsForPerson() || h.wakeNotes(id) != 1 {
			t.Fatalf("%s: after its agent began a turn: awaits %q, %d wake rows; want it asking for its slot with its ask open, one row", name, got.Awaits, h.wakeNotes(id))
		}
		h.slotBack(id)
		if got := h.get(id); !got.WaitsForPerson() || got.HoldsNoSlot() {
			t.Fatalf("%s: with its slot back: %s awaits %q; want it waiting for its answer with its slot", name, got.State, got.Awaits)
		}
		h.turn(id, 2)
		h.advance(domain.ParkAfter)
		h.sweep(id)
		if got := h.get(id); got.Awaits != domain.AwaitsParked {
			t.Fatalf("%s: ten minutes after that turn's end the task awaits %q, want it parked again", name, got.Awaits)
		}
	}
}

// A session that keeps beginning turns by itself holds its slot for each no longer than the run's time limit from the slot
// back, as a message's turn does, and gives it up between them as any idle thread does.
func TestASessionThatKeepsBeginningTurnsHoldsItsSlotNoLongerThanTheTimeLimit(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	for n := int64(1); n <= 3; n++ {
		h.works(id, n)
		h.slotBack(id)
		if got := h.get(id); !got.Deadline.Equal(h.clock.Now().Add(cfg.TimeLimit)) {
			t.Fatalf("turn %d: deadline %v, want the time limit from the slot back, %v", n+1, got.Deadline, h.clock.Now().Add(cfg.TimeLimit))
		}
		h.turn(id, n+1)
		h.advance(domain.ParkAfter)
		h.sweep(id)
		if got := h.get(id); !got.HoldsNoSlot() {
			t.Fatalf("ten minutes after turn %d ended the task awaits %q, want it parked", n+1, got.Awaits)
		}
	}
	h.works(id, 4)
	h.slotBack(id)
	h.advance(cfg.TimeLimit)
	if got := h.sweep(id); got.Live() {
		t.Fatalf("a turn that never ends: %s at the time limit, want the task ended", got)
	}
}

// The line moor types when the slot is back begins a turn of its own: the task runs on its slot, asks for none again and
// writes no second row of what woke it.
func TestTheSlotBackLineAfterASelfBegunTurnWakesNothingMore(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	h.works(id, 1)
	out := h.slotBack(id)
	line, owed := domain.SlotBackOwed(h.get(id).Run, out.Events)
	if !owed {
		t.Fatal("the slot back owes no line")
	}
	h.ok(h.report(id, task.Report{Kind: task.Noted, Text: domain.NoteText(domain.PhaseLineOut, line)}))
	if again := h.works(id, 1); len(again.Events) != 0 {
		t.Fatalf("the working report heard again wrote %d rows", len(again.Events))
	}
	h.turn(id, 2)
	h.works(id, 2)
	if got := h.get(id); got.State != domain.Running || got.WantsSlot() || got.HoldsNoSlot() {
		t.Fatalf("on the slot-back line's turn: %s awaits %q, want running on its slot", got.State, got.Awaits)
	}
	h.turn(id, 3)
	if why := h.idleHolding(id); why != "" || h.wakeNotes(id) != 1 {
		t.Fatalf("after the slot-back line's turn: %s, %d wake rows; want idle, one row", why, h.wakeNotes(id))
	}
}

// A working report that arrives after the end of the same turn, out of order, wakes no parked task.
func TestALateWorkingReportWakesNoParkedTask(t *testing.T) {
	t.Parallel()
	for name, park := range map[string]func(*harness) domain.TaskID{"idle": (*harness).parkedIdle, "asking": (*harness).parkedAsking} {
		h := newHarness(t)
		id := park(h)
		was := h.get(id).Awaits
		if out := h.works(id, 0); len(out.Events) != 0 || h.get(id).Awaits != was {
			t.Fatalf("%s: the late report wrote %d rows and the task awaits %q, want nothing changed from %q", name, len(out.Events), h.get(id).Awaits, was)
		}
	}
}

// A working report for an older run is refused, and one for an ended task wakes nothing.
func TestAWorkingReportForAnOlderRunOrAnEndedTaskWakesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	stale := task.Report{Kind: task.Working, Run: h.get(id).Run - 1, Runner: "r1", Turn: 1}
	if _, err := h.svc.Report(h.ctx(), id, stale); !errors.Is(err, task.ErrStaleReport) || h.get(id).WantsSlot() {
		t.Fatalf("a report of an older run: %v, wants its slot %v; want it refused and nothing asked", err, h.get(id).WantsSlot())
	}
	h.ok(h.svc.End(h.ctx(), id))
	h.works(id, 1)
	if got := h.get(id); got.State != domain.Done || h.wakeNotes(id) != 0 {
		t.Fatalf("an ended task: %s with %d wake rows, want done with none", got.State, h.wakeNotes(id))
	}
}

// A thread woken by its agent's own turn waits for its slot exactly as one a message woke, so the machine gives slots to
// both in the same order and neither goes ahead of the other.
func TestASelfBegunTurnWaitsForTheSlotAsAMessagesWakeDoes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	byLine, byItself := h.parkedIdle(), h.parkedIdle()
	h.ok(h.svc.Steer(h.ctx(), byLine))
	h.works(byItself, 1)
	a, b := h.get(byLine), h.get(byItself)
	if a.State != b.State || a.Awaits != b.Awaits || a.WantsSlot() != b.WantsSlot() || !a.Deadline.Equal(b.Deadline) {
		t.Fatalf("woken by a message: %s %q deadline %v; by its agent: %s %q deadline %v; want the same wait", a.State, a.Awaits, a.Deadline, b.State, b.Awaits, b.Deadline)
	}
}
