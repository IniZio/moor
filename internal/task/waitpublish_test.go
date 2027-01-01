package task_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// waitingOnAsk is a task of flow that published once, asked a person and ended its turn, so it waits on the ask.
func (h *harness) waitingOnAsk(flow domain.Flow) domain.TaskID {
	h.t.Helper()
	var id domain.TaskID
	if flow != domain.Answering {
		id = h.reach(flow, domain.Running)
		h.publish(id, "d1")
	} else {
		id = h.reach(flow, domain.Done)
	}
	h.ok(h.svc.Asked(h.ctx(), id))
	h.turn(id, 1)
	if got := h.get(id); !got.WaitsForPerson() {
		h.t.Fatalf("%s task = %s awaits %q, want it waiting on its ask", flow, got.State, got.Awaits)
	}
	return id
}

// A person's message to a task that waits on its ask starts a turn in which the agent publishes. The version is kept,
// the task still waits on the open ask, and the turn's end leaves it waiting, so the ask can still be decided.
func TestATaskWaitingOnItsAskPublishesTheTurnAMessageStarted(t *testing.T) {
	t.Parallel()
	for _, flow := range []domain.Flow{domain.Plain, domain.Evented, domain.Threaded} {
		h := newHarness(t)
		id := h.waitingOnAsk(flow)
		h.hears(id, "add the blog repository too")
		h.works(id, 1)
		if _, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d2", Digest: "d2"}); err != nil {
			t.Fatalf("%s: publish after the message: %v", flow, err)
		}
		h.turn(id, 2)
		got := h.get(id)
		if !got.WaitsForPerson() {
			t.Fatalf("%s: task = %s awaits %q, want it still waiting on its ask", flow, got.State, got.Awaits)
		}
		if versions, _ := h.mem.Versions(h.ctx(), id); len(versions) != 2 {
			t.Fatalf("%s: %d versions, want the second one kept", flow, len(versions))
		}
		h.ok(h.svc.Answered(h.ctx(), id, "ann", 0))
		if got := h.get(id); got.State != domain.Running {
			t.Fatalf("%s: answered task is %s, want it running", flow, got.State)
		}
	}
}

// A publish heard after the turn ended, with no message, is the same work: the task keeps it and waits on, and still
// gives up its slot ten minutes after that turn's end.
func TestALatePublishOnAWaitingTaskKeepsTheVersionAndTheWait(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.waitingOnAsk(domain.Evented)
	park := h.get(id).IdleUntil
	h.publish(id, "d2")
	if got := h.get(id); !got.WaitsForPerson() || got.IdleUntil.IsZero() || !got.IdleUntil.Equal(park) {
		t.Fatalf("task = %s awaits %q, park at %v; want it waiting on its ask, park at %v", got.State, got.Awaits, got.IdleUntil, park)
	}
}

// A task that gave up its slot for a person takes a publish without a slot, as a version needs no Box.
func TestAParkedTaskPublishesAndStaysParked(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.parked()
	h.publish(id, "d1")
	if got := h.get(id); !got.GaveUpSlot() || !got.WaitsForPerson() {
		t.Fatalf("task = %s awaits %q, want it still parked on its ask", got.State, got.Awaits)
	}
}

// A task that waits for the tasks it started holds no slot and runs nothing, so it takes no publish: only a wait on a
// person's ask keeps a version.
func TestATaskWaitingForTheTasksItStartedRefusesAPublish(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.reach(domain.Evented, domain.Running)
	h.ok(h.svc.WaitForStarted(h.ctx(), id))
	if _, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d1", Digest: "d1"}); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("err = %v, want the publish refused", err)
	}
	if got := h.get(id); !got.WaitsForStarted() {
		t.Fatalf("task = %s awaits %q, want it waiting for the tasks it started", got.State, got.Awaits)
	}
}

// A task whose publish is posted back to its source takes none while it waits on an ask: the post would end it with the
// ask still open, so the agent publishes once the ask is decided.
func TestAnAnsweringTaskWaitingOnItsAskRefusesAPublish(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := h.waitingOnAsk(domain.Answering)
	if _, err := h.svc.Publish(h.ctx(), id, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d2", Digest: "d2"}); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("err = %v, want the publish refused", err)
	}
	if got := h.get(id); !got.WaitsForPerson() {
		t.Fatalf("task = %s awaits %q, want it waiting on its ask", got.State, got.Awaits)
	}
}
