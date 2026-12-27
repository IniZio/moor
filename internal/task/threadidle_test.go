package task_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A question the agent of a thread's task asks stays a question while the person takes their time, and the answer runs
// the task again. Only the turn after it idles the task.
func TestAQuestionInAThreadsTaskStaysAQuestionAndItsAnswerRunsIt(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Threaded, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	h.turn(id, 1)
	if got := h.get(id); !got.WaitsForPerson() || got.Idle() || got.HoldsNoSlot() {
		t.Fatalf("asking task = %+v, want it waiting for a person with its slot", got)
	}
	h.advance(domain.ParkAfter)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); !got.WaitsForPerson() || got.Idle() || got.Awaits != domain.AwaitsParked {
		t.Fatalf("parked asking task = %+v, want it still waiting for a person", got)
	}
	h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
	h.ok(h.report(id, task.Report{Kind: task.SlotBack}))
	if got := h.get(id); got.State != domain.Running {
		t.Fatalf("answered task is %s, want running", got.State)
	}
	h.turn(id, 2)
	if got := h.get(id); !got.Idle() || got.WaitsForPerson() {
		t.Fatalf("task after the answered turn = %+v, want it idle with no question", got)
	}
}

// A message to an idle thread's task, or to one that asks, goes in the same way; only the idle one runs again on it.
func TestAMessageWakesAnIdleThreadsTaskButNotOneThatAsks(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	idle := h.reach(domain.Threaded, domain.Running)
	h.turn(idle, 1)
	asking := h.reach(domain.Threaded, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), asking))
	h.ok(h.svc.Steer(h.ctx(), idle))
	h.ok(h.svc.Steer(h.ctx(), asking))
	if got := h.get(idle).State; got != domain.Running {
		t.Errorf("idle task is %s after a message, want running", got)
	}
	if got := h.get(asking); !got.WaitsForPerson() {
		t.Errorf("asking task = %+v after a message, want it still waiting for its answer", got)
	}
}
