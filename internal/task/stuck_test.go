package task_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const stuckScreen = "Overwrite package-lock.json? It was changed by hand.\n❯ Yes, overwrite\n  No, keep the file"

// stuckHarness runs the service with a terminal prompt limit of 15 minutes and the watches given.
func stuckHarness(t *testing.T, watches ...map[domain.Person]domain.Watches) *harness {
	t.Helper()
	h := newHarness(t)
	c := cfg
	c.StuckLimit = 15 * time.Minute
	c.Watches = func(context.Context) (map[domain.Person]domain.Watches, error) {
		if len(watches) == 0 {
			return nil, nil
		}
		return watches[0], nil
	}
	h.svc = task.New(h.mem, h.clock, c)
	return h
}

func (h *harness) prompt(id domain.TaskID, screen string) {
	h.t.Helper()
	h.ok(h.report(id, task.Report{Kind: task.Blocked, Text: screen}))
}

func TestATaskAnEventStartedFailsAtATerminalPromptNobodyCanBeToldOf(t *testing.T) {
	h := stuckHarness(t)
	id := h.reach(domain.Evented, domain.Running)
	if k := h.get(id).StartedBy.Kind(); k != domain.PersonEvent {
		t.Fatalf("the event task was started by %q", h.get(id).StartedBy)
	}
	h.prompt(id, stuckScreen)
	if got := h.get(id).StuckUntil; !got.Equal(h.clock.Now().Add(15 * time.Minute)) {
		t.Fatalf("stuck until %v, want 15 minutes on", got)
	}
	h.advance(15*time.Minute - time.Second)
	if h.ok(h.svc.TimeLimit(h.ctx(), id)); h.get(id).State != domain.Running {
		t.Fatalf("failed early: %s", h.get(id).State)
	}
	h.advance(time.Second)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	got := h.get(id)
	if got.State != domain.Failed || got.Failure != "nobody answered a terminal prompt\n\n"+stuckScreen {
		t.Fatalf("task = %s %q, want failed with the line and the screen", got.State, got.Failure)
	}
}

func TestAPromptThatClearsClearsItsDeadlineAndTheTaskRunsOn(t *testing.T) {
	h := stuckHarness(t)
	id := h.reach(domain.Evented, domain.Running)
	h.prompt(id, stuckScreen)
	h.advance(10 * time.Minute)
	h.prompt(id, "")
	if got := h.get(id).StuckUntil; !got.IsZero() {
		t.Fatalf("a cleared prompt left the deadline %v", got)
	}
	h.advance(time.Hour - 11*time.Minute)
	if h.ok(h.svc.TimeLimit(h.ctx(), id)); h.get(id).State != domain.Running {
		t.Fatalf("a task whose prompt cleared moved to %s", h.get(id).State)
	}
}

func TestATaskAPersonStartedWaitsAtItsPromptUntilItsTimeLimit(t *testing.T) {
	h := stuckHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	h.prompt(id, stuckScreen)
	h.advance(30 * time.Minute)
	if h.ok(h.svc.TimeLimit(h.ctx(), id)); h.get(id).State != domain.Running || !h.get(id).StuckUntil.IsZero() {
		t.Fatalf("a person's task at a prompt moved to %s", h.get(id).State)
	}
	h.advance(30 * time.Minute)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.State != domain.Failed || strings.Contains(got.Failure, "terminal prompt") {
		t.Fatalf("task = %s %q, want failed at its time limit", got.State, got.Failure)
	}
}

func TestAWatcherWhoCanBeToldKeepsAnEventTaskWaitingAtItsPrompt(t *testing.T) {
	h := stuckHarness(t, map[domain.Person]domain.Watches{"lee": {domain.RepoScope(app): true}})
	id := h.reach(domain.Evented, domain.Running)
	h.prompt(id, stuckScreen)
	if got := h.get(id).StuckUntil; !got.IsZero() {
		t.Fatalf("a watched task got the deadline %v", got)
	}
	h.advance(30 * time.Minute)
	if h.ok(h.svc.TimeLimit(h.ctx(), id)); h.get(id).State != domain.Running {
		t.Fatalf("a watched task moved to %s", h.get(id).State)
	}
}

func TestAWatcherWhoCameSinceThePromptKeepsTheTaskAtItsDeadline(t *testing.T) {
	watches := map[domain.Person]domain.Watches{}
	h := stuckHarness(t, watches)
	id := h.reach(domain.Evented, domain.Running)
	h.prompt(id, stuckScreen)
	watches["lee"] = domain.Watches{domain.RepoScope(app): true}
	h.advance(15 * time.Minute)
	h.ok(h.svc.TimeLimit(h.ctx(), id))
	if got := h.get(id); got.State != domain.Running || !got.StuckUntil.IsZero() {
		t.Fatalf("task = %s until %v, want running with no prompt deadline", got.State, got.StuckUntil)
	}
}
