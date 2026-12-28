package task_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// notes counts the note rows of task id whose text is text.
func (h *harness) notes(id domain.TaskID, text string) int {
	n := 0
	for _, r := range h.mem.Events(id) {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil && d.Text == text {
			n++
		}
	}
	return n
}

// refusedNotes counts the rows of task id that say a later turn its agent began by itself left it parked.
func (h *harness) refusedNotes(id domain.TaskID) int {
	return h.notes(id, domain.NoteText(domain.PhaseSlotRefused, domain.StaysParked))
}

// selfCycle is the loop of 28 December: turn n+1 begins by itself, takes the slot when the task asks for it, ends a
// minute on, and ten minutes later the task parks. It tells whether the task held its slot in that turn.
func (h *harness) selfCycle(id domain.TaskID, n int64) bool {
	h.t.Helper()
	h.works(id, n)
	if h.get(id).WantsSlot() {
		h.slotBack(id)
	}
	got := h.get(id)
	held := got.State.Live() && !got.HoldsNoSlot()
	h.advance(time.Minute)
	h.turn(id, n+1)
	h.advance(domain.ParkAfter)
	h.sweep(id)
	return held
}

// A thread nobody talks to, whose session keeps beginning turns by itself after its Box stops, takes its slot back by
// itself once: over 300 cycles it holds the slot for one, writes one row that says it stays parked, and ends at its idle
// end. A turn of that one slot-back that never ends holds the slot no longer than the run's time limit.
func TestAThreadNobodyTalksToTakesItsSlotBackByItselfOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	held := 0
	for n := int64(1); n <= 300 && h.get(id).State.Live(); n++ {
		if h.selfCycle(id, n) {
			held++
		}
	}
	if got := h.get(id); held != 1 || h.wakeNotes(id) != 1 || h.refusedNotes(id) != 1 || got.State.Live() {
		t.Fatalf("held its slot in %d turns, %d wake rows, %d refused rows, ended %s; want 1, 1, 1 and the thread ended", held, h.wakeNotes(id), h.refusedNotes(id), got.State)
	}
	h = newHarness(t)
	id = h.parkedIdle()
	h.works(id, 1)
	h.slotBack(id)
	if got := h.get(id); !got.Deadline.Equal(h.clock.Now().Add(cfg.TimeLimit)) {
		t.Fatalf("its one slot-back by itself: deadline %v, want the time limit from the slot back, %v", got.Deadline, h.clock.Now().Add(cfg.TimeLimit))
	}
	h.advance(cfg.TimeLimit)
	if got := h.sweep(id); got.Live() {
		t.Fatalf("a self-begun turn that never ends: %s at the time limit, want the task ended", got)
	}
}

// A person's message after the refused ask wakes the thread as any message does, and gives back its one slot-back by
// itself.
func TestAPersonsMessageGivesTheThreadItsSelfBegunSlotBackAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	h.selfCycle(id, 1)
	if h.selfCycle(id, 2) || h.selfCycle(id, 3) || h.refusedNotes(id) != 1 {
		t.Fatalf("its agent's later turns took the slot, or wrote %d refused rows; want parked with one", h.refusedNotes(id))
	}
	h.hears(id, "still there?")
	if got := h.get(id); !got.WantsSlot() {
		t.Fatalf("after a message: awaits %q, want it asking for its slot", got.Awaits)
	}
	h.slotBack(id)
	if got := h.get(id); got.State != domain.Running || h.lastReason(id) != domain.ReasonWokenSlotBack {
		t.Fatalf("with its slot back: %s for %q, want running for %q", got.State, h.lastReason(id), domain.ReasonWokenSlotBack)
	}
	h.works(id, 4)
	h.turn(id, 5)
	h.advance(domain.ParkAfter)
	h.sweep(id)
	if !h.selfCycle(id, 5) || h.wakeNotes(id) != 2 {
		t.Fatalf("its agent's next turn by itself: %d wake rows, awaits %q; want the slot taken again with a second row", h.wakeNotes(id), h.get(id).Awaits)
	}
}

// A turn its agent began by itself that ends before the slot comes gets no slot: the ask is withdrawn, no line is owed,
// the task is parked as it was, and its one slot-back by itself is not spent.
func TestASelfBegunTurnThatEndsBeforeTheSlotComesGetsNone(t *testing.T) {
	t.Parallel()
	for name, park := range map[string]func(*harness) domain.TaskID{"idle": (*harness).parkedIdle, "asking": (*harness).parkedAsking, "free prompt": (*harness).parked} {
		h := newHarness(t)
		id := park(h)
		before := h.get(id)
		was := before.Awaits
		h.works(id, 1)
		h.turn(id, 2)
		out := h.slotBack(id)
		got := h.get(id)
		if _, owed := domain.SlotBackOwed(got.Run, out.Events); owed || got.WantsSlot() || !got.HoldsNoSlot() || got.Awaits != was || got.Deadline.IsZero() != before.Deadline.IsZero() {
			t.Fatalf("%s: the slot after the turn ended: line owed %v, awaits %q, deadline %v; want no line, parked as %q with a deadline as before", name, owed, got.Awaits, got.Deadline, was)
		}
		h.works(id, 2)
		h.slotBack(id)
		if got := h.get(id); got.HoldsNoSlot() {
			t.Fatalf("%s: its agent's next turn by itself: awaits %q, want its slot back", name, got.Awaits)
		}
	}
}

// A person's message after the agent's own ask, before the slot comes, wakes the thread as a message: its row says so,
// and the one slot-back by itself is not spent.
func TestAMessageAfterASelfBegunAskWakesTheThreadAsAMessage(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	h.works(id, 1)
	h.hears(id, "go on")
	h.slotBack(id)
	if got := h.get(id); got.State != domain.Running || h.lastReason(id) != domain.ReasonWokenSlotBack {
		t.Fatalf("with its slot back: %s for %q, want running for %q", got.State, h.lastReason(id), domain.ReasonWokenSlotBack)
	}
	h.turn(id, 2)
	h.advance(domain.ParkAfter)
	h.sweep(id)
	if !h.selfCycle(id, 2) {
		t.Fatalf("its agent's next turn by itself: awaits %q, want the slot taken", h.get(id).Awaits)
	}
}

// A key in the browser terminal is a person's input as a message is: the steer of the first key wakes the thread the
// refused ask left parked, and gives back its one slot-back by itself.
func TestAKeyInTheTerminalGivesTheThreadItsSelfBegunSlotBackAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	h.selfCycle(id, 1)
	if h.selfCycle(id, 2) || h.refusedNotes(id) != 1 {
		t.Fatalf("its agent's later turn took the slot, or wrote %d refused rows; want parked with one", h.refusedNotes(id))
	}
	h.ok(h.svc.Steer(h.ctx(), id))
	if got := h.get(id); !got.WantsSlot() {
		t.Fatalf("after a key: awaits %q, want it asking for its slot", got.Awaits)
	}
	h.slotBack(id)
	h.works(id, 3)
	h.turn(id, 4)
	h.advance(domain.ParkAfter)
	h.sweep(id)
	if !h.selfCycle(id, 4) || h.wakeNotes(id) != 2 {
		t.Fatalf("its agent's next turn by itself: %d wake rows, awaits %q; want the slot taken again with a second row", h.wakeNotes(id), h.get(id).Awaits)
	}
}

// A thread whose agent keeps beginning turns that end before the slot comes keeps its idle end: each withdrawn ask
// leaves the end where it was, and the thread ends there, though no slot ever comes in time.
func TestWithdrawnSelfAsksLeaveTheThreadsIdleEnd(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parkedIdle()
	end := h.get(id).Deadline
	for n := int64(1); n <= 300 && h.get(id).State.Live(); n++ {
		h.works(id, n)
		h.turn(id, n+1)
		h.advance(domain.ParkAfter)
		if h.get(id).WantsSlot() {
			h.slotBack(id)
		}
		if got := h.get(id); got.State.Live() && !got.Deadline.Equal(end) {
			t.Fatalf("cycle %d: the end moved to %v, want it at %v", n, got.Deadline, end)
		}
		h.sweep(id)
	}
	if got := h.get(id); got.State.Live() || got.EndedAt.After(end.Add(domain.ParkAfter)) {
		t.Fatalf("after 300 withdrawn asks: %s, ended %v; want the thread ended at its idle end %v", got.State, got.EndedAt, end)
	}
}
