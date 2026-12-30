package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func inArm(id, arm string, n int64) domain.Task {
	t := queuedAt(id, n)
	t.ArmRun = domain.TaskID(arm)
	return t
}

func TestTasksOfArmListsTheTasksOfThatArmOldestFirstAndNoOthers(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	for _, k := range []domain.Task{
		inArm("10", "10", 5), inArm("3", "10", 5), inArm("7", "10", 2), inArm("11", "10", 9),
		inArm("20", "20", 1), inArm("21", "20", 3), queuedAt("30", 4),
	} {
		mustCreate(t, s, k)
	}
	got, err := s.TasksOfArm(context.Background(), "10")
	if err != nil || !slices.Equal(ids(got), []domain.TaskID{"7", "3", "10", "11"}) {
		t.Fatalf("tasks of arm 10 = %v, %v, want 7 3 10 11: oldest first, then by the length of the id", ids(got), err)
	}
	if got, err := s.TasksOfArm(context.Background(), "20"); err != nil || !slices.Equal(ids(got), []domain.TaskID{"20", "21"}) {
		t.Errorf("tasks of arm 20 = %v, %v, want 20 21", ids(got), err)
	}
	if got, err := s.TasksOfArm(context.Background(), ""); err != nil || len(got) != 0 {
		t.Errorf("tasks of no arm = %v, %v, want none: a task of no arm belongs to none", ids(got), err)
	}
	if got, err := s.TasksOfArm(context.Background(), "99"); err != nil || len(got) != 0 {
		t.Errorf("tasks of arm 99 = %v, %v, want none", ids(got), err)
	}
}

func TestStateRowsReadEveryStateRowOfAnyLengthOfTaskAndNoOtherRow(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	long := queuedAt("a", 1)
	long.LastSeq = 700
	var rows []domain.EventRow
	for seq := int64(1); seq <= 700; seq++ {
		r := row("a", seq)
		if seq%100 == 0 {
			data, _ := json.Marshal(domain.StateData{From: "running", To: "waiting", Reason: fmt.Sprint("r", seq)})
			r.Kind, r.Data = domain.KindState, data
		}
		rows = append(rows, r)
	}
	if _, err := s.Save(context.Background(), domain.TaskWrite{Task: long, Create: true, Events: rows}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, queuedAt("b", 2))
	got, err := s.StateRows(context.Background(), []domain.TaskID{"a", "b"})
	if err != nil || len(got["a"]) != 7 || len(got["b"]) != 0 {
		t.Fatalf("state rows = %d of a, %d of b, %v, want 7 and 0", len(got["a"]), len(got["b"]), err)
	}
	if last := got["a"][6]; last.Seq != 700 || last.Task != "a" || last.Kind != domain.KindState || !last.At.Equal(time.Unix(700, 0)) {
		t.Errorf("newest state row %+v, want seq 700 of a", last)
	}
}
