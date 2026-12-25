package task_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func (h *harness) turn(id domain.TaskID, n int64) {
	h.t.Helper()
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.TurnEnded, Run: h.get(id).Run, Turn: n}))
}

// parked is a running task that asked a person, ended its turn and waited until it gave up its slot.
func (h *harness) parked() domain.TaskID {
	h.t.Helper()
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.turn(id, 1)
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); !got.GaveUpSlot() || !got.WaitsForPerson() {
		h.t.Fatalf("task = %+v, want it to have given up its slot", got)
	}
	return id
}

func TestATaskGivesUpItsSlotTenMinutesAfterTheTurnThatAskedEnds(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.HoldsNoSlot() {
		t.Fatal("the task gave up its slot while its agent still worked")
	}
	h.turn(id, 1)
	h.advance(domain.ParkAfter / 2)
	h.turn(id, 1)
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.Working, Run: h.get(id).Run}))
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.HoldsNoSlot() {
		t.Fatal("the task gave up its slot though its agent works again")
	}
	h.turn(id, 2)
	h.advance(domain.ParkAfter)
	if !h.get(id).Due(h.clock.Now()) {
		t.Fatal("the sweep does not pick the task up")
	}
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.Awaits != domain.AwaitsParked {
		t.Fatalf("task awaits %q, want its slot given up", got.Awaits)
	}
}

func TestAnAnswerToATaskWithNoSlotWaitsForOneThenRunsIt(t *testing.T) {
	h := newHarness(t)
	id := h.parked()
	run := h.get(id).Run
	if _, err := h.svc.Report(h.ctx(), id, task.Report{Kind: task.SlotBack, Run: run}); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("err = %v, want no slot given to a task nobody answered", err)
	}
	h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
	h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
	if got := h.get(id); got.State != domain.Waiting || got.Awaits != domain.AwaitsSlot || got.WaitsForPerson() {
		t.Fatalf("task = %+v, want it waiting for a slot", got)
	}
	out := h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.SlotBack, Run: run}))
	got := h.get(id)
	if got.State != domain.Running || got.Deadline != h.clock.Now().Add(cfg.TimeLimit) {
		t.Fatalf("task = %+v, want running with its limit started again", got)
	}
	if _, owed := domain.SlotBackOwed(run, out.Events); !owed {
		t.Fatal("the rows of the slot given back owe no line")
	}
}

func TestATaskWithAnAskStillOpenWaitsForAPersonAgainOnceItHasItsSlot(t *testing.T) {
	for name, wants := range map[string]func(*harness, domain.TaskID){
		"one of two answered":   func(h *harness, id domain.TaskID) { h.ok(h.svc.Answered(h.ctx(), id, "ann", 1)) },
		"its agent needs a Box": func(h *harness, id domain.TaskID) { h.ok(h.svc.WantSlot(h.ctx(), id)) },
		"answered, then asked again": func(h *harness, id domain.TaskID) {
			h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
			h.ok(h.svc.Asked(h.ctx(), id))
		},
	} {
		h := newHarness(t)
		id := h.parked()
		wants(h, id)
		if got := h.get(id); !got.WantsSlot() || !got.WaitsForPerson() {
			t.Fatalf("%s: task = %+v, want it to want its slot with an ask open", name, got)
		}
		h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.SlotBack, Run: h.get(id).Run}))
		if got := h.get(id); got.State != domain.Waiting || got.HoldsNoSlot() {
			t.Fatalf("%s: task = %+v, want it waiting for a person with its slot", name, got)
		}
	}
}

func TestAnAskOfATaskWithNoSlotStillExpires(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Answering, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.turn(id, 1)
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if !h.get(id).GaveUpSlot() {
		t.Fatal("the task kept its slot")
	}
	h.advance(cfg.AskExpiry)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.State != domain.Unanswered {
		t.Fatalf("task is %s, want unanswered", got.State)
	}
}

func TestATurnThatEndedWithoutASlotDoesNotEndTheTaskOnceItRuns(t *testing.T) {
	h := newHarness(t)
	id := h.parked()
	failed := task.Report{Kind: task.TurnEnded, Run: h.get(id).Run, Turn: 2, Text: "overloaded"}
	h.ok(h.svc.Report(h.ctx(), id, failed))
	h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.SlotBack, Run: failed.Run}))
	h.ok(h.svc.Report(h.ctx(), id, failed))
	if got := h.get(id); got.State != domain.Running {
		t.Fatalf("task is %s (%s), want running", got.State, got.Failure)
	}
}

func TestATaskThatHoldsItsSlotDoesNotAskForIt(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.ok(h.svc.WantSlot(h.ctx(), id))
	if got := h.get(id); got.WantsSlot() {
		t.Fatalf("task = %+v, want it unchanged", got)
	}
}
