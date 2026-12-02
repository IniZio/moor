package task_test

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestATaskThatNamesNoHarnessJoinsTheExperimentUnlessATryMeasuresIt(t *testing.T) {
	h := newHarness(t)
	settings := domain.Settings{Harness: "claude", Experiments: []domain.Experiment{{Name: "launcher", Field: domain.FieldHarness, Arms: []domain.Arm{{Value: "grok", Weight: 1}, {Value: "cursor", Weight: 1}}}}}
	svc := task.New(h.mem, h.clock, task.Config{HarnessFor: func(_ context.Context, id domain.TaskID) (string, map[string]string, error) {
		hn, arms := settings.HarnessFor(id)
		return hn, arms, nil
	}})
	arm := settings.Experiments[0].ArmOf
	ev := domain.Event{Source: source, Group: "g", Rev: "r1"}
	cases := []struct {
		name    string
		start   func() (task.Outcome, error)
		harness string
		arms    map[string]string
	}{
		{"person, no harness", func() (task.Outcome, error) {
			return svc.StartByPerson(h.ctx(), task.StartInput{ID: "p1", Repo: h.repo, Prompt: "p", By: "ann"})
		}, arm("p1"), map[string]string{"launcher": arm("p1")}},
		{"person names one", func() (task.Outcome, error) {
			return svc.StartByPerson(h.ctx(), task.StartInput{ID: "p2", Repo: h.repo, Prompt: "p", By: "ann", Harness: "opencode"})
		}, "opencode", nil},
		{"event", func() (task.Outcome, error) {
			return svc.StartByEvent(h.ctx(), task.EventInput{ID: "e1", Repo: h.repo, Spec: spec, Event: ev, Prompt: "p"})
		}, arm("e1"), map[string]string{"launcher": arm("e1")}},
		{"measured by a Try", func() (task.Outcome, error) {
			tried := ev
			tried.Group = ev.Group.ForTry("e2")
			return svc.StartByEvent(h.ctx(), task.EventInput{ID: "e2", Repo: h.repo, Spec: spec, Event: tried, Prompt: "p"})
		}, "claude", nil},
	}
	for _, c := range cases {
		got := h.ok(c.start()).Task
		stored := h.get(got.ID)
		if got.Harness != c.harness || stored.Harness != c.harness || len(stored.Experiments) != len(c.arms) || stored.Experiments["launcher"] != c.arms["launcher"] {
			t.Errorf("%s: harness %q stored %q arms %v, want %q %v", c.name, got.Harness, stored.Harness, stored.Experiments, c.harness, c.arms)
		}
	}
	h.slot("p1")
	h.ok(h.report("p1", task.Report{Kind: task.PartFailed}))
	if r := h.ok(svc.Retry(h.ctx(), "p1-again", "p1", "ann")).Task; r.Harness != arm("p1") || r.Experiments["launcher"] != arm("p1") {
		t.Errorf("a retry left its old arm: %q %v", r.Harness, r.Experiments)
	}
}
