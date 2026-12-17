package task_test

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// keyless refuses ann every agent but grok, as a person with only her grok key stored.
func keyless(_ context.Context, who domain.Person, harness string) error {
	if who == "ann" && harness != "grok" {
		return &domain.MissingKeyError{Agent: harness, Key: "anthropic"}
	}
	return nil
}

func TestAStartByHandWithoutThePersonsKeyIsRefusedBeforeAnyTaskIsMade(t *testing.T) {
	h := newHarness(t)
	svc := task.New(h.mem, h.clock, task.Config{OwnKey: keyless})
	var missing *domain.MissingKeyError
	_, err := svc.StartByPerson(h.ctx(), task.StartInput{ID: "t1", Repo: h.repo, Prompt: "p", By: "ann", Harness: "claude"})
	if !errors.As(err, &missing) || missing.Key != "anthropic" || missing.Agent != "claude" {
		t.Fatalf("a start without the key: %v", err)
	}
	if _, err := h.mem.Load(h.ctx(), "t1"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the refused start made task t1: %v", err)
	}
	h.ok(svc.StartByPerson(h.ctx(), task.StartInput{ID: "t2", Repo: h.repo, Prompt: "p", By: "ann", Harness: "grok"}))
	h.ok(svc.StartByPerson(h.ctx(), task.StartInput{ID: "t3", Repo: h.repo, Prompt: "p", By: "bob", Harness: "claude"}))
	ev := task.EventInput{ID: "e1", Repo: h.repo, Spec: spec, Event: domain.Event{Source: source, Group: "g", Rev: "r1"}, Prompt: "p", Harness: "claude"}
	h.ok(svc.StartByEvent(h.ctx(), ev))
	ev.ID, ev.Event.Rev, ev.By = "e2", "r2", "ann"
	if _, err := svc.StartByEvent(h.ctx(), ev); !errors.As(err, &missing) {
		t.Errorf("a Run by hand without the key: %v", err)
	}
	if _, err := h.mem.Load(h.ctx(), "e2"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the refused Run made task e2: %v", err)
	}
}

func TestARetryByHandUsesThePressersKey(t *testing.T) {
	h := newHarness(t)
	svc := task.New(h.mem, h.clock, task.Config{OwnKey: keyless})
	h.ok(svc.StartByPerson(h.ctx(), task.StartInput{ID: "old", Repo: h.repo, Prompt: "p", By: "bob", Harness: "claude"}))
	h.slot("old")
	h.ok(h.report("old", task.Report{Kind: task.PartFailed}))
	var missing *domain.MissingKeyError
	if _, err := svc.Retry(h.ctx(), "again", "old", "ann"); !errors.As(err, &missing) {
		t.Errorf("ann's retry of bob's task without her key: %v", err)
	}
	if got := h.ok(svc.RetryAs(h.ctx(), "grok", "old", "ann", "grok")).Task.StartedBy; got != "ann" {
		t.Errorf("the retry was started by %q, want the presser", got)
	}
}
