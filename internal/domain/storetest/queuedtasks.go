package storetest

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// waitingQueue is the queue read: the queued tasks with the slots each holds, in the order WaitingTasks gives, which puts
// a task that an older waiting task started ahead of its own age.
func waitingQueue(t *testing.T, s MachineStore) {
	ctx := context.Background()
	starter := onMachine("p1", domain.Waiting, "", 1)
	starter.Awaits = domain.AwaitsStarted
	old, child, wide := onMachine("old", domain.Queued, "", 2), onMachine("child", domain.Queued, "", 3), onMachine("wide", domain.Queued, "", 4)
	old.Boxes, child.Boxes, wide.Boxes = 2, 0, 3
	started, _ := json.Marshal(domain.TaskStartContext{Parent: "p1"})
	child.Spec = &domain.Spec{Name: "map", File: "specs/map.yaml"}
	child.Event = &domain.Event{Source: domain.TaskSource, Group: domain.TaskStartGroup("child"), Rev: "r-child", Context: started}
	for _, task := range []domain.Task{starter, old, child, wide, onMachine("run", domain.Running, "", 5)} {
		if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)}); err != nil {
			t.Fatal(err)
		}
	}
	want := []domain.QueuedTask{{ID: "child", Slots: 1}, {ID: "old", Slots: 2}, {ID: "wide", Slots: 3}}
	got, err := s.WaitingQueue(ctx)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("queue = %v, %v; want %v: p1 waits for child, which goes ahead of the older task, and a task whose Boxes is 0 holds 1", got, err, want)
	}
	ids, err := s.WaitingTasks(ctx, 10)
	if err != nil || len(ids) != len(got) {
		t.Fatalf("waiting = %v, %v", ids, err)
	}
	for i, id := range ids {
		if got[i].ID != id {
			t.Errorf("the queue read puts %s at %d, WaitingTasks puts %s", got[i].ID, i, id)
		}
	}
}
