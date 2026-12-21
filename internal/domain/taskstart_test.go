package domain_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskTellsWhichTaskStartedIt(t *testing.T) {
	ctx, _ := json.Marshal(domain.TaskStartContext{Parent: "41", Saved: "Project map"})
	started := domain.Task{Event: &domain.Event{Source: domain.TaskSource, Context: ctx}}
	if id, ok := started.StartedByTask(); !ok || id != "41" {
		t.Errorf("StartedByTask = %q, %v, want 41", id, ok)
	}
	if _, ok := (domain.Task{Event: &domain.Event{Source: "github"}}).StartedByTask(); ok {
		t.Error("a task of a webhook was read as started by a task")
	}
	if _, ok := (domain.Task{}).StartedByTask(); ok {
		t.Error("a plain task was read as started by a task")
	}
}

func TestATaskOfTheTaskSourceWithAnUnreadableContextIsStillStartedByATask(t *testing.T) {
	if _, ok := (domain.Task{Event: &domain.Event{Source: domain.TaskSource, Context: []byte("{")}}).StartedByTask(); !ok {
		t.Error("a task of the task source, whose context is lost, may start a task")
	}
}

func TestTheSameInputIsTheSameGroupAndNoSpaceMatters(t *testing.T) {
	a, b, c := domain.TaskStartGroup("map the checkout"), domain.TaskStartGroup(" map the checkout\n"), domain.TaskStartGroup("map the cart")
	if a != b || a == c {
		t.Errorf("groups %q %q %q, want the first two equal and the third not", a, b, c)
	}
}
