package task_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func (h *harness) named(id domain.TaskID) []domain.NamedTask {
	h.t.Helper()
	got, err := h.mem.NamedTasks(h.ctx(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return got
}

// A thread's agent names work the person asked for, and again when the ask grows. Naming writes the task and a note on
// the session, and moves nothing: the session runs as it did.
func TestAThreadsAgentNamesATaskAndTheThreadStaysAsItWas(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	before := h.get(id)
	first, err := h.svc.NameTask(h.ctx(), id, 0, "Fix the footer", "make it sticky")
	if err != nil || first.Number != 1 || first.Title != "Fix the footer" {
		t.Fatalf("named %+v, %v; want task 1, Fix the footer", first, err)
	}
	grown, err := h.svc.NameTask(h.ctx(), id, 1, "Fix the footer", "make it sticky and dark")
	if err != nil || grown.Number != 1 || grown.Ask != "make it sticky and dark" {
		t.Fatalf("named again %+v, %v; want task 1 with the grown ask", grown, err)
	}
	after := h.get(id)
	if after.State != before.State || after.Awaits != before.Awaits || after.Run != before.Run || !after.IdleUntil.Equal(before.IdleUntil) {
		t.Errorf("session went from %+v to %+v, want it as it was", before, after)
	}
	if got := h.named(id); len(got) != 1 || got[0].Ask != "make it sticky and dark" {
		t.Errorf("session holds %+v, want the one task with its grown ask", got)
	}
}

// Done writes the result and nothing else: the turn's end idles the thread as it always does, and ten idle minutes give
// the slot up.
func TestATaskDoneLeavesTheThreadIdleHoldingItsSlotUntilParkAfter(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	if _, err := h.svc.NameTask(h.ctx(), id, 0, "Fix the footer", ""); err != nil {
		t.Fatal(err)
	}
	done, err := h.svc.FinishNamedTask(h.ctx(), id, 1, "footer is sticky", "")
	if err != nil || !done.Done() || done.Result != "footer is sticky" {
		t.Fatalf("finished %+v, %v; want it done with its result", done, err)
	}
	if got := h.get(id); got.State != domain.Running || got.Idle() {
		t.Fatalf("task after done = %s idle %v, want it running until its turn ends", got.State, got.Idle())
	}
	h.turn(id, 1)
	if why := h.idleHolding(id); why != "" {
		t.Fatal(why)
	}
	h.advance(domain.ParkAfter - 1)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if why := h.idleHolding(id); why != "" {
		t.Fatalf("just before park time: %s", why)
	}
	h.advance(1)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.Awaits != domain.AwaitsIdleParked || !got.HoldsNoSlot() {
		t.Errorf("after park time the task awaits %q, holds no slot %v; want it parked", got.Awaits, got.HoldsNoSlot())
	}
}

func TestANamedTaskIsRefusedOutsideAThread(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented} {
		id := h.reach(flow, domain.Running)
		_, err := h.svc.NameTask(h.ctx(), id, 0, "Fix the footer", "")
		if !refused(err) || !strings.Contains(err.Error(), "thread") {
			t.Errorf("%s task named: err = %v, want a refusal that says it is for a thread", flow, err)
		}
		_, err = h.svc.FinishNamedTask(h.ctx(), id, 1, "done", "")
		if !refused(err) || !strings.Contains(err.Error(), "thread") {
			t.Errorf("%s task finished: err = %v, want a refusal that says it is for a thread", flow, err)
		}
		if got := h.named(id); len(got) != 0 {
			t.Errorf("%s task holds %+v, want none", flow, got)
		}
	}
}

// The thread stays one session: the message after done wakes the session it ended a turn in, and naming the same number
// reopens the task while a new number names another.
func TestTheNextMessageAfterDoneGoesToTheSameSession(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	if _, err := h.svc.NameTask(h.ctx(), id, 0, "Fix the footer", ""); err != nil {
		t.Fatal(err)
	}
	h.turn(id, 1)
	if _, err := h.svc.FinishNamedTask(h.ctx(), id, 1, "footer is sticky", "out.html"); err != nil {
		t.Fatal(err)
	}
	h.ok(h.svc.Steer(h.ctx(), id))
	if got := h.get(id); got.ID != id || got.State != domain.Running || got.Idle() {
		t.Fatalf("session after the next message = %+v, want the same session running", got)
	}
	reopened, err := h.svc.NameTask(h.ctx(), id, 1, "Fix the footer", "and the header")
	if err != nil || reopened.Done() {
		t.Fatalf("named again %+v, %v; want task 1 open again", reopened, err)
	}
	second, err := h.svc.NameTask(h.ctx(), id, 0, "Add a favicon", "")
	if err != nil || second.Number != 2 {
		t.Fatalf("named another %+v, %v; want task 2", second, err)
	}
	if got := h.named(id); len(got) != 2 {
		t.Errorf("session holds %d tasks, want 2", len(got))
	}
}
