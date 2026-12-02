package task_test

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestATaskRunsTheHarnessItNames(t *testing.T) {
	h := newHarness(t)
	got := h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: h.repo, Prompt: "p", By: "ann", Harness: "cursor"})).Task
	if got.Harness != "cursor" || h.get("t1").Harness != "cursor" {
		t.Fatalf("harness %q, stored %q", got.Harness, h.get("t1").Harness)
	}
	if _, err := h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "t2", Repo: h.repo, Prompt: "p", By: "ann", Harness: "../x"}); !errors.Is(err, task.ErrBadInput) {
		t.Errorf("a path as a harness: err = %v", err)
	}
}

func TestATaskThatNamesNoHarnessTakesTheSettingsDefault(t *testing.T) {
	h := newHarness(t)
	in := task.StartInput{ID: "t1", Repo: h.repo, Prompt: "p", By: "ann"}
	if got := h.ok(h.svc.StartByPerson(h.ctx(), in)).Task.Harness; got != domain.DefaultHarness {
		t.Errorf("with no settings reader: %q", got)
	}
	read := task.New(h.mem, h.clock, task.Config{Harnesses: func(context.Context) (domain.Harnesses, error) {
		return func(domain.TaskID) (string, map[string]string) { return "opencode", nil }, nil
	}})
	in.ID = "t2"
	if got := h.ok(read.StartByPerson(h.ctx(), in)).Task.Harness; got != "opencode" {
		t.Errorf("with the settings' default opencode: %q", got)
	}
	ev := task.EventInput{ID: "e1", Repo: h.repo, Spec: spec, Event: domain.Event{Source: source, Group: "g", Rev: "r1"}, Prompt: "p"}
	if got := h.ok(read.StartByEvent(h.ctx(), ev)).Task.Harness; got != "opencode" {
		t.Errorf("an event task with the default opencode: %q", got)
	}
	ev.ID, ev.Event.Rev, ev.Harness = "e2", "r2", "cursor"
	if got := h.ok(read.StartByEvent(h.ctx(), ev)).Task.Harness; got != "cursor" {
		t.Errorf("a spec's own harness lost to the default: %q", got)
	}
}

func TestARetryKeepsTheHarnessAndMayTakeAnother(t *testing.T) {
	h := newHarness(t)
	h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: "old", Repo: h.repo, Prompt: "p", By: "ann", Harness: "cursor"}))
	h.slot("old")
	h.ok(h.report("old", task.Report{Kind: task.PartFailed}))
	if got := h.ok(h.svc.Retry(h.ctx(), "same", "old", "ann")).Task.Harness; got != "cursor" {
		t.Errorf("a retry ran on %q", got)
	}
	if got := h.ok(h.svc.RetryAs(h.ctx(), "other", "old", "ann", "claude")).Task.Harness; got != "claude" {
		t.Errorf("a retry given claude ran on %q", got)
	}
}
