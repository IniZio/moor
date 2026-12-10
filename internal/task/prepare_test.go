package task_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestARevokeEndsAPrepareTaskThatStillWaits(t *testing.T) {
	h := newHarness(t)
	in := domain.PrepareStart{ID: "p", Repo: h.repo, Commit: "c1", By: "ann", Prompt: "prepare", Mark: domain.Prepare{Machine: "m1", Key: "k1"}}
	h.ok(h.svc.StartPrepare(h.ctx(), in))
	for range 2 {
		if got := h.ok(h.svc.MachineRevoked(h.ctx(), "p")).Task; got.State != domain.Cancelled {
			t.Fatalf("the task is %s", got.State)
		}
	}
}

func TestOnlyAPrepareTaskMaySaveAndOnlyItsMachineTakesIt(t *testing.T) {
	h := newHarness(t)
	mark := domain.Prepare{Machine: "m1", Key: "k1", Setup: "make setup"}
	in := domain.PrepareStart{ID: "p", Repo: h.repo, Commit: "c1", By: "ann", Prompt: "prepare", Mark: mark}
	got := h.ok(h.svc.StartPrepare(h.ctx(), in)).Task
	if !got.MaySave() || *got.Prepare != mark || got.Commit != "c1" || got.Ref != "" || len(got.Repos) != 1 {
		t.Fatalf("the Prepare task is %+v", got)
	}
	if again := h.ok(h.svc.StartPrepare(h.ctx(), in)); len(again.Events) != 0 {
		t.Error("the same start made a second task")
	}
	if _, err := h.svc.Report(h.ctx(), "p", task.Report{Kind: task.SlotTaken, Runner: "m2"}); !refused(err) {
		t.Errorf("another machine took it: %v", err)
	}
	h.ok(h.svc.Report(h.ctx(), "p", task.Report{Kind: task.SlotTaken, Runner: "m1"}))
	h.ok(h.report("p", task.Report{Kind: task.PartFailed}))
	if _, err := h.svc.Retry(h.ctx(), "again", "p", "ann"); !refused(err) {
		t.Errorf("a retry of it: %v", err)
	}
	if plain := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "q", Repo: h.repo, Prompt: "p", By: "ann"})).Task; plain.MaySave() {
		t.Error("a person's task may save")
	}
}
