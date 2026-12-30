package store

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func startedBy(id string, parent domain.TaskID) domain.Task {
	t := newTask(id, domain.Revision("task-"+id))
	ctx, _ := json.Marshal(domain.TaskStartContext{Parent: parent, Saved: "Project map"})
	t.Event = &domain.Event{Source: domain.TaskSource, Group: domain.TaskStartGroup(id), Rev: t.Event.Rev, Context: ctx}
	return t
}

func TestStartedByListsTheTasksATaskStartedAndNoOthers(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	mustCreate(t, s, newTask("1", "r1"))
	for _, k := range []domain.Task{startedBy("2", "1"), startedBy("3", "1"), startedBy("4", "9")} {
		mustCreate(t, s, k)
	}
	got, err := s.StartedBy(context.Background(), "1")
	if err != nil || len(got) != 2 || got[0].ID != "2" || got[1].ID != "3" {
		t.Fatalf("started by 1 = %v, %v, want 2 and 3", ids(got), err)
	}
	if got, err := s.StartedBy(context.Background(), "5"); err != nil || len(got) != 0 {
		t.Errorf("started by 5 = %v, %v, want none", ids(got), err)
	}
}

func ids(ts []domain.Task) []domain.TaskID {
	var out []domain.TaskID
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}
