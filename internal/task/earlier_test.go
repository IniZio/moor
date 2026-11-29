package task_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// finished starts a task of the quiet source on group, which ends on its publish, and publishes it.
func (h *harness) finished(group, rev string) domain.TaskID {
	h.t.Helper()
	id := h.id("ev")
	h.ok(h.svc.StartByEvent(h.ctx(), h.evInFrom(id, quiet, group, rev)))
	h.running(id)
	h.publish(id, rev)
	if got := h.get(id).State; got != domain.Done {
		h.t.Fatalf("task %s is %s, want done", id, got)
	}
	return id
}

func TestATaskThatFailedBeforeItsSessionStartedIsReleasedAtOnce(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Failed)
	got := h.get(id)
	if !got.KeepUntil.Equal(got.EndedAt) || got.Kept(h.clock.Now(), false) {
		t.Fatalf("keep until %v, ended %v: the window should have ended with the task", got.KeepUntil, got.EndedAt)
	}
	if out := h.ok(h.svc.Released(h.ctx(), id)); len(out.Events) != 1 || releasedRows(h, id) != 1 {
		t.Fatalf("the release wrote %d rows", len(out.Events))
	}
}

func TestAFailureInTheSessionKeepsTheWindow(t *testing.T) {
	h := newHarness(t)
	id := h.start(domain.Plain, "")
	h.running(id)
	h.ok(h.report(id, task.Report{Kind: task.PartLost, Text: "the box container is gone"}))
	if got := h.get(id); !got.KeepUntil.Equal(got.EndedAt.Add(cfg.KeepWindow)) {
		t.Fatalf("keep until %v, ended %v", got.KeepUntil, got.EndedAt)
	}
}

func TestAnEarlierRunIsReleasedWhenTheGraceEndsOnceANewerRunPastWaitingExists(t *testing.T) {
	h := newHarness(t)
	first := h.finished("pr-7", "r1")
	h.advance(domain.EarlierRunKeep)
	if _, err := h.svc.Released(h.ctx(), first); !refused(err) {
		t.Fatalf("with no newer run the grace does not apply: err = %v", err)
	}
	second := h.id("ev")
	h.ok(h.svc.StartByEvent(h.ctx(), h.evInFrom(second, quiet, "pr-7", "r2")))
	if _, err := h.svc.Released(h.ctx(), first); !refused(err) {
		t.Fatalf("a newer run that still waits does not count: err = %v", err)
	}
	h.slot(second)
	h.ok(h.svc.Released(h.ctx(), first))
	if releasedRows(h, first) != 1 || releasedRows(h, second) != 0 {
		t.Errorf("release rows: first %d, second %d, want 1 and 0", releasedRows(h, first), releasedRows(h, second))
	}
}

func TestAnEarlierRunIsKeptForTheGraceWhenTheNewerRunComesFirst(t *testing.T) {
	h := newHarness(t)
	first := h.finished("pr-7", "r1")
	second := h.id("ev")
	h.ok(h.svc.StartByEvent(h.ctx(), h.evInFrom(second, quiet, "pr-7", "r2")))
	h.slot(second)
	h.advance(domain.EarlierRunKeep - time.Second)
	if _, err := h.svc.Released(h.ctx(), first); !refused(err) {
		t.Fatalf("released inside the grace: err = %v", err)
	}
	h.advance(time.Second)
	h.ok(h.svc.Released(h.ctx(), first))
}

func TestASteerInsideTheGraceReopensAnEarlierRunAndAfterItIsRefused(t *testing.T) {
	h := newHarness(t)
	first, other := h.finished("pr-7", "r1"), h.finished("pr-8", "r1")
	second := h.id("ev")
	h.ok(h.svc.StartByEvent(h.ctx(), h.evInFrom(second, quiet, "pr-7", "r2")))
	h.slot(second)
	h.advance(domain.EarlierRunKeep - time.Second)
	if got := h.ok(h.svc.Steer(h.ctx(), first)).Task; got.State != domain.Running {
		t.Fatalf("a steer inside the grace left the earlier run %s", got.State)
	}
	h.advance(time.Second)
	if _, err := h.svc.Released(h.ctx(), first); !refused(err) {
		t.Fatalf("a reopened run is released: err = %v", err)
	}
	if got := h.ok(h.svc.Steer(h.ctx(), other)).Task; got.State != domain.Running {
		t.Errorf("the run of another pull request was %s, want it open for steering", got.State)
	}
}

func TestASteerAfterTheGraceOfAnEarlierRunIsRefusedAndTheNewestRunTakesIt(t *testing.T) {
	h := newHarness(t)
	first := h.finished("pr-7", "r1")
	second := h.id("ev")
	h.ok(h.svc.StartByEvent(h.ctx(), h.evInFrom(second, quiet, "pr-7", "r2")))
	h.slot(second)
	h.advance(domain.EarlierRunKeep)
	if _, err := h.svc.Steer(h.ctx(), first); !refused(err) {
		t.Fatalf("a steer after the grace: err = %v", err)
	}
	h.up(second)
	h.publish(second, "r2")
	h.advance(time.Hour)
	if got := h.ok(h.svc.Steer(h.ctx(), second)).Task; got.State != domain.Running {
		t.Errorf("the newest run was %s, want it open for steering within its window", got.State)
	}
}

func TestPromptsOfOnePersonOnARepositoryAreOneWorkAndAnotherPersonsAreNot(t *testing.T) {
	h := newHarness(t)
	end := func(by domain.Person, repo domain.Repo) domain.TaskID {
		id := h.id("person")
		h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: id, Repo: repo, Prompt: "look at it", By: by}))
		h.running(id)
		h.publish(id, string(id))
		return id
	}
	mine, theirs, elsewhere := end("ann", app), end("bo", app), end("ann", blog)
	h.advance(domain.EarlierRunKeep)
	newest := end("ann", app)
	h.advance(domain.EarlierRunKeep)
	h.ok(h.svc.Released(h.ctx(), mine))
	for _, id := range []domain.TaskID{theirs, elsewhere, newest} {
		if _, err := h.svc.Released(h.ctx(), id); !refused(err) {
			t.Errorf("%s was released: err = %v", id, err)
		}
	}
}
