package task_test

import (
	"testing"

	"github.com/IniZio/moor/internal/task"
)

func TestOnlyTheHostATaskAsksForTakesItAndAKeySentWithAnotherHostIsRefused(t *testing.T) {
	h := newHarness(t)
	in := task.StartInput{ID: "t1", Repo: h.repo, Prompt: "p", By: "ann", Host: "m2"}
	if got := h.ok(h.svc.StartByPerson(h.ctx(), in)).Task; got.Host != "m2" {
		t.Fatalf("the task asks for %q, want m2", got.Host)
	}
	other := in
	other.Host = "m1"
	if _, err := h.svc.StartByPerson(h.ctx(), other); err == nil {
		t.Error("the same id started with another host")
	}
	if _, err := h.svc.Report(h.ctx(), "t1", task.Report{Kind: task.SlotTaken, Runner: "m1"}); !refused(err) {
		t.Errorf("m1 took it: %v", err)
	}
	h.ok(h.svc.Report(h.ctx(), "t1", task.Report{Kind: task.SlotTaken, Runner: "m2"}))
}
