package task_test

import (
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestATaskWaitingForTheTasksItStartedRunsAgainWhenTheyEnd(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.WaitForStarted(h.ctx(), id))
	got := h.get(id)
	if !got.WaitsForStarted() || got.Deadline != h.clock.Now().Add(cfg.AskExpiry) {
		t.Fatalf("task = %+v, want waiting for its started tasks until the ask expiry", got)
	}
	n := len(h.mem.Events(id))
	h.ok(h.svc.WaitForStarted(h.ctx(), id))
	if len(h.mem.Events(id)) != n {
		t.Fatal("a repeated wait wrote again")
	}
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.StartsEnded, Run: got.Run}))
	got = h.get(id)
	if got.State != domain.Running || got.Awaits != domain.AwaitsPerson || got.Deadline != h.clock.Now().Add(cfg.TimeLimit) {
		t.Fatalf("task = %+v, want running with its limit started again", got)
	}
	if d := lastState(h, id); d.From != "waiting" || d.Reason != "the tasks it started have ended" {
		t.Fatalf("state row = %+v", d)
	}
}

func TestAWaitForStartedTasksFailsWhenTheyDoNotEndInTime(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.WaitForStarted(h.ctx(), id))
	h.advance(cfg.AskExpiry)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	got := h.get(id)
	if got.State != domain.Failed || got.Failure != "the tasks it started did not all end in time" || got.Awaits != domain.AwaitsPerson {
		t.Fatalf("task = %+v, want failed for the wait", got)
	}
}

func TestATaskWaitingForAPersonIsNotWokenByItsStartedTasks(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Asked(h.ctx(), id))
	run := h.get(id).Run
	if _, err := h.svc.Report(h.ctx(), id, task.Report{Kind: task.StartsEnded, Run: run}); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("err = %v, want refused", err)
	}
	if _, err := h.svc.WaitForStarted(h.ctx(), id); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("err = %v, want a wait for tasks refused while a person is asked", err)
	}
	if got := h.get(id); !got.WaitsForPerson() {
		t.Fatalf("task = %+v, want still waiting for a person", got)
	}
	h.advance(30 * 24 * time.Hour)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.State != domain.Waiting {
		t.Fatalf("a task a person started stopped waiting for its ask: %s", got.State)
	}
}

func TestOnlyTheWakeOrAnEndTakesATaskOutOfItsWaitForStartedTasks(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.WaitForStarted(h.ctx(), id))
	moves := []struct {
		name string
		move func() (task.Outcome, error)
	}{
		{"an ask", func() (task.Outcome, error) { return h.svc.Asked(h.ctx(), id) }},
		{"the last answer", func() (task.Outcome, error) { return h.svc.Answered(h.ctx(), id, "ann", 0) }},
		{"an answer with asks open", func() (task.Outcome, error) { return h.svc.Answered(h.ctx(), id, "ann", 1) }},
		{"a relaunch that closed its asks", func() (task.Outcome, error) { return h.svc.AsksSuperseded(h.ctx(), id) }},
	}
	for _, m := range moves {
		if _, err := m.move(); !errors.Is(err, domain.ErrRefused) {
			t.Errorf("%s: err = %v, want refused", m.name, err)
		}
		if got := h.get(id); !got.WaitsForStarted() {
			t.Fatalf("%s moved the task to %s waiting for %q", m.name, got.State, got.Awaits)
		}
	}
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.StartsEnded, Run: h.get(id).Run}))
	if got := h.get(id); got.State != domain.Running {
		t.Fatalf("the wake left the task %s", got.State)
	}
}
