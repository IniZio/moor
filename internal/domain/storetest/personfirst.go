package storetest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func saveAll(t *testing.T, s MachineStore, tasks ...domain.Task) {
	t.Helper()
	for _, task := range tasks {
		if _, err := s.Save(context.Background(), domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)}); err != nil {
			t.Fatal(err)
		}
	}
}

func check(id domain.TaskID, n int64, personWaits bool) domain.Task {
	t := evented(id, domain.Revision("r-"+id))
	t.Event.Group = domain.EventGroup("acme/shop#" + id)
	t.CreatedAt, t.PersonWaits = at(n), personWaits
	return t
}

func wantQueue(t *testing.T, s MachineStore, want []domain.TaskID, why string) {
	t.Helper()
	got, err := s.WaitingTasks(context.Background(), len(want)+5)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("queue = %v, %v\nwant    %v: %s", got, err, want, why)
	}
}

// personFirst is twenty bot checks and a schedule queued, then a person's prompt and a person's check.
func personFirst(t *testing.T, s MachineStore) {
	var tasks []domain.Task
	var bots []domain.TaskID
	for i := range 20 {
		id := domain.TaskID(fmt.Sprintf("bot%02d", i))
		tasks, bots = append(tasks, check(id, int64(i+1), false)), append(bots, id)
	}
	schedule := check("schedule", 21, false)
	prompt := onMachine("prompt", domain.Queued, "", 22)
	prompt.PersonWaits = true
	saveAll(t, s, append(tasks, schedule, prompt, check("pr", 23, true))...)
	wantQueue(t, s, append([]domain.TaskID{"prompt", "pr"}, append(bots, "schedule")...), "the tasks a person waits on first, each group first in, first out")
}

// childrenInGroup is a task each of two waiting starters started, behind a later task of its own group.
func childrenInGroup(t *testing.T, s MachineStore) {
	var tasks []domain.Task
	for _, personWaits := range []bool{true, false} {
		name := fmt.Sprint(personWaits)
		starter := onMachine(domain.TaskID("starter-"+name), domain.Waiting, "", 1)
		starter.Awaits, starter.PersonWaits = domain.AwaitsStarted, personWaits
		child := check(domain.TaskID("child-"+name), 30, personWaits)
		started, _ := json.Marshal(domain.TaskStartContext{Parent: starter.ID})
		child.Event = &domain.Event{Source: domain.TaskSource, Group: domain.TaskStartGroup(name), Rev: "r-" + domain.Revision(name), Context: started}
		tasks = append(tasks, starter, child, check(domain.TaskID("own-"+name), 10, personWaits))
	}
	saveAll(t, s, tasks...)
	wantQueue(t, s, []domain.TaskID{"child-true", "own-true", "child-false", "own-false"}, "a child goes at its waiting starter's age inside its own group")
}
