package task_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// doneTurn has the agent of thread id name a task, finish it and end its turn, the order task_done comes in.
func (h *harness) doneTurn(id domain.TaskID, n int64) {
	h.t.Helper()
	h.works(id, n-1)
	if _, err := h.svc.NameTask(h.ctx(), id, 0, "Fix the footer", ""); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.svc.FinishNamedTask(h.ctx(), id, 1, "footer is sticky", ""); err != nil {
		h.t.Fatal(err)
	}
	h.sweep(id)
	if got := h.get(id); got.State != domain.Running {
		h.t.Fatalf("task after done and before its turn ended = %s, want it running", got.State)
	}
	h.turn(id, n)
}

// keepsUsualWait says what is wrong unless task id holds its slot until ParkAfter after its turn ended, then parks.
func (h *harness) keepsUsualWait(id domain.TaskID, parked domain.Awaits) string {
	h.t.Helper()
	h.advance(domain.ParkAfter - 1)
	h.sweep(id)
	if got := h.get(id); got.HoldsNoSlot() {
		return "gave up its slot before ParkAfter"
	}
	h.advance(1)
	h.sweep(id)
	if got := h.get(id); got.Awaits != parked {
		return "awaits " + string(got.Awaits) + " after ParkAfter, want " + string(parked)
	}
	return ""
}

func TestAThreadWhoseNamedTasksAreAllDoneGivesUpItsSlotWhenTheTurnEnds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.doneTurn(id, 1)
	if !h.get(id).Due(h.clock.Now()) {
		t.Fatal("the sweep does not pick the task up when its turn ends")
	}
	h.sweep(id)
	if got := h.get(id); got.Awaits != domain.AwaitsIdleParked || !got.HoldsNoSlot() {
		t.Errorf("task awaits %q, holds no slot %v; want it parked at once", got.Awaits, got.HoldsNoSlot())
	}
}

func TestAThreadWithAnOpenNamedTaskKeepsItsSlotForTheUsualWait(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.works(id, 0)
	for _, title := range []string{"Fix the footer", "Add a favicon"} {
		if _, err := h.svc.NameTask(h.ctx(), id, 0, title, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.FinishNamedTask(h.ctx(), id, 1, "footer is sticky", ""); err != nil {
		t.Fatal(err)
	}
	h.turn(id, 1)
	if why := h.keepsUsualWait(id, domain.AwaitsIdleParked); why != "" {
		t.Error(why)
	}
}

func TestAThreadThatNamedNothingKeepsItsSlotForTheUsualWait(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.turn(id, 1)
	if why := h.keepsUsualWait(id, domain.AwaitsIdleParked); why != "" {
		t.Error(why)
	}
}

// The message wakes it as it wakes any parked thread, and a task reopened in that turn brings the usual wait back.
func TestAMessageAfterAnEarlyParkWakesTheThreadLikeAnyParkedThread(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.doneTurn(id, 1)
	h.sweep(id)
	h.ok(h.svc.Steer(h.ctx(), id))
	if got := h.get(id); got.Awaits != domain.AwaitsWoken {
		t.Fatalf("parked thread awaits %q after a message, want it woken to wait for its slot", got.Awaits)
	}
	h.slotBack(id)
	if got := h.get(id); got.State != domain.Running {
		t.Fatalf("woken thread is %s once its slot is back, want running", got.State)
	}
	h.works(id, 1)
	if _, err := h.svc.NameTask(h.ctx(), id, 1, "Fix the footer", "and the header"); err != nil {
		t.Fatal(err)
	}
	h.turn(id, 2)
	if why := h.keepsUsualWait(id, domain.AwaitsIdleParked); why != "" {
		t.Error(why)
	}
}

// Only a thread's agent names tasks, so the rows here are written past the service that refuses them elsewhere.
func TestATaskOutsideAThreadIsNeverParkedEarly(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	if _, err := h.mem.NameTask(h.ctx(), id, 0, "Fix the footer", "", h.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.mem.FinishNamedTask(h.ctx(), id, 1, "footer is sticky", "", h.clock.Now()); err != nil {
		t.Fatal(err)
	}
	h.ok(h.svc.Asked(h.ctx(), id))
	h.turn(id, 1)
	if why := h.keepsUsualWait(id, domain.AwaitsParked); why != "" {
		t.Error(why)
	}
}
