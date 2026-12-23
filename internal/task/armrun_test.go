package task_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestAnEventTaskHoldsTheArmRunItsStartNamesAndNoneWhenItNamesNone(t *testing.T) {
	h := newHarness(t)
	ev := task.EventInput{ID: "e1", Repo: h.repo, Spec: spec, Event: domain.Event{Source: source, Group: "g", Rev: "r1"}, Prompt: "p", ArmRun: "e1"}
	if got := h.ok(h.svc.StartByEvent(h.ctx(), ev)).Task; got.ArmRun != "e1" || h.get("e1").ArmRun != "e1" {
		t.Fatalf("arm run %q, stored %q, want e1", got.ArmRun, h.get("e1").ArmRun)
	}
	ev.ID, ev.ArmRun, ev.Event.Rev = "e2", "", "r2"
	if got := h.ok(h.svc.StartByEvent(h.ctx(), ev)).Task; got.ArmRun != "" || h.get("e2").ArmRun != "" {
		t.Errorf("arm run %q, stored %q, want none", got.ArmRun, h.get("e2").ArmRun)
	}
}
