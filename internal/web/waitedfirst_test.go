package web

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// slotsTaken is a machine whose slots the holders take.
type slotsTaken struct {
	noMachines
	holders []domain.TaskID
}

func (s slotsTaken) Machines(context.Context) ([]domain.Machine, error) {
	return []domain.Machine{stored("m1", "", domain.Room{Slots: 1, Holders: s.holders})}, nil
}

// parentTask is a task reader that loads the one parent and finds no run ahead.
type parentTask struct{ oneTask }

func (parentTask) RunAhead(context.Context, domain.Task) (domain.Task, bool, error) {
	return domain.Task{}, false, nil
}

func mapStartedBy(parent domain.TaskID) domain.Task {
	t := mapRun("1850", domain.Queued)
	ctx, _ := json.Marshal(domain.TaskStartContext{Parent: parent, Saved: "Project map"})
	t.Event = &domain.Event{Source: domain.TaskSource, Context: ctx}
	return t
}

func TestAQueuedTaskThatATaskWaitsForSaysSoUnderTheTasksTakingTheSlots(t *testing.T) {
	parent := domain.Task{ID: "1848", State: domain.Waiting, Awaits: domain.AwaitsStarted}
	s := &server{deps: Deps{Tasks: parentTask{oneTask{t: parent}}, Machines: slotsTaken{holders: []domain.TaskID{"1837"}}}}
	v := s.waitsFor(context.Background(), mapStartedBy("1848"))
	if v == nil || v.Head != "Every machine's slots are taken by" || v.More != "#1848 waits for this task, so it goes ahead of older queued tasks." {
		t.Fatalf("wait = %+v, want the slots taken and #1848 waiting for it", v)
	}
	parent.State = domain.Running
	s.deps.Tasks = parentTask{oneTask{t: parent}}
	if v := s.waitsFor(context.Background(), mapStartedBy("1848")); v == nil || v.More != "" {
		t.Errorf("a task whose starter runs, not waiting for it: %+v", v)
	}
}
