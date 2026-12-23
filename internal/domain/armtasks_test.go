package domain_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var armT0 = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

func armAt(min int) time.Time { return armT0.Add(time.Duration(min) * time.Minute) }

func armState(min int, from, to domain.State, reason string) domain.EventRow {
	data, _ := json.Marshal(domain.StateData{From: from.String(), To: to.String(), Reason: reason})
	return domain.EventRow{At: armAt(min), Kind: domain.KindState, Data: data}
}

func armWaits(min int) domain.EventRow {
	return armState(min, domain.Running, domain.Waiting, domain.ReasonWaitsForStarted)
}

func armWakes(min int) domain.EventRow {
	return armState(min, domain.Waiting, domain.Running, domain.ReasonStartsEnded)
}

func TestWorkedIsTheTimeATaskWorkedLessWhatItWaitedForTheTasksItStarted(t *testing.T) {
	t.Parallel()
	note := domain.EventRow{At: armAt(1), Kind: domain.KindNote, Data: json.RawMessage(`{"text":"hi"}`)}
	starting := armState(2, domain.Queued, domain.Starting, "a machine took it")
	cases := []struct {
		name         string
		rows         []domain.EventRow
		created, end time.Time
		want         time.Duration
		ok           bool
	}{
		{"no wait, from the start", []domain.EventRow{note, starting}, armAt(0), armAt(12), 10 * time.Minute, true},
		{"no state row, from creation", nil, armAt(0), armAt(12), 12 * time.Minute, true},
		{"one wait in the middle", []domain.EventRow{starting, armWaits(4), armWakes(9)}, armAt(0), armAt(12), 5 * time.Minute, true},
		{"two waits", []domain.EventRow{starting, armWaits(3), armWakes(5), armWaits(7), armWakes(10)}, armAt(0), armAt(12), 5 * time.Minute, true},
		{"a wait open at the end closes at the end", []domain.EventRow{starting, armWaits(6), armState(12, domain.Waiting, domain.Failed, "ran out of time")}, armAt(0), armAt(12), 4 * time.Minute, true},
		{"a wait with no row after it closes at the end", []domain.EventRow{starting, armWaits(6)}, armAt(0), armAt(12), 4 * time.Minute, true},
		{"a wait that the next row closes after the end is cut at the end", []domain.EventRow{starting, armWaits(6), armWakes(15)}, armAt(0), armAt(12), 4 * time.Minute, true},
		{"a task that has not ended", []domain.EventRow{starting, armWaits(4), armWakes(9)}, armAt(0), time.Time{}, 0, false},
		{"a wait for a person is not subtracted", []domain.EventRow{starting, armState(4, domain.Running, domain.Waiting, "waiting for an answer"), armState(9, domain.Waiting, domain.Running, "answered")}, armAt(0), armAt(12), 10 * time.Minute, true},
		{"only the wait for started tasks is subtracted among others", []domain.EventRow{starting, armState(3, domain.Running, domain.Waiting, "waiting for an answer"), armState(5, domain.Waiting, domain.Running, "answered"), armWaits(6), armWakes(8)}, armAt(0), armAt(12), 8 * time.Minute, true},
	}
	for _, c := range cases {
		got, ok := domain.Worked(c.rows, c.created, c.end)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: Worked = %v, %v, want %v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func armOf(id string, min int, parent domain.TaskID) domain.Task {
	t := domain.Task{ID: domain.TaskID(id), CreatedAt: armAt(min), ArmRun: "1"}
	if parent != "" {
		ctx, _ := json.Marshal(domain.TaskStartContext{Parent: parent})
		t.Event = &domain.Event{Source: domain.TaskSource, Context: ctx}
	}
	return t
}

func armTreeText(got []domain.ArmTask) string {
	out := ""
	for _, a := range got {
		out += string(rune('0'+a.Depth)) + ":" + string(a.ID) + " "
	}
	return out
}

func TestArmTreePutsEachStartedTaskRightAfterItsStarterOneDeeper(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		tasks []domain.Task
		want  string
	}{
		{"one task", []domain.Task{armOf("1", 0, "")}, "0:1 "},
		{"a chain of three", []domain.Task{armOf("3", 2, "2"), armOf("1", 0, ""), armOf("2", 1, "1")}, "0:1 1:2 2:3 "},
		{"two tasks started by the same task, oldest first", []domain.Task{armOf("1", 0, ""), armOf("4", 3, "1"), armOf("2", 1, "1"), armOf("3", 2, "2")}, "0:1 1:2 2:3 1:4 "},
		{"a task whose starter is missing hangs under the first task", []domain.Task{armOf("1", 0, ""), armOf("2", 1, "9"), armOf("3", 2, "1")}, "0:1 1:2 1:3 "},
		{"a task of the task source with a lost starter hangs under the first task", []domain.Task{armOf("1", 0, ""), {ID: "2", CreatedAt: armAt(1), ArmRun: "1", Event: &domain.Event{Source: domain.TaskSource}}}, "0:1 1:2 "},
		{"a task that names itself as its starter is not lost", []domain.Task{armOf("1", 0, ""), armOf("2", 1, "2")}, "0:1 1:2 "},
		{"two tasks that name each other are not lost", []domain.Task{armOf("1", 0, ""), armOf("2", 1, "3"), armOf("3", 2, "2")}, "0:1 1:2 2:3 "},
		{"the first task is the one whose id is the arm run", []domain.Task{armOf("2", 0, ""), armOf("1", 1, "")}, "0:1 1:2 "},
		{"no tasks", nil, ""},
	}
	for _, c := range cases {
		if got := armTreeText(domain.ArmTree(c.tasks)); got != c.want {
			t.Errorf("%s: tree %q, want %q", c.name, got, c.want)
		}
	}
}
