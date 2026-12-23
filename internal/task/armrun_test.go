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

// The task an arm run names sits apart from the real tasks of its event: it supersedes none, and none supersedes it.
func TestATaskOfAnArmRunNeitherSupersedesNorIsSupersededByARealTaskOfItsEvent(t *testing.T) {
	h := newHarness(t)
	start := func(id domain.TaskID, rev domain.Revision, arm domain.TaskID) {
		h.ok(h.svc.StartByEvent(h.ctx(), task.EventInput{ID: id, Repo: h.repo, Spec: spec, Event: domain.Event{Source: source, Group: "g", Rev: rev}, Prompt: "p", ArmRun: arm, CancelInProgress: true}))
	}
	start("real1", "r1", "")
	start("arm", "r2", "arm")
	if got := h.get("real1").State; got != domain.Queued {
		t.Errorf("the arm's task left real1 %s, want queued", got)
	}
	start("real2", "r3", "")
	for id, want := range map[domain.TaskID]domain.State{"real1": domain.Superseded, "arm": domain.Queued, "real2": domain.Queued} {
		if got := h.get(id).State; got != want {
			t.Errorf("task %s is %s, want %s", id, got, want)
		}
	}
}
