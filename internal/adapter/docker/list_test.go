package docker

import (
	"slices"
	"testing"
)

func TestAListedTaskHoldsItsPartsAndNoneOfItsOneShotContainers(t *testing.T) {
	k := Key{Task: "1", Run: 1, Gen: 1}
	var cs []Container
	for _, p := range []Part{BoxProxy, Relay, DeskProxy, Desk, Box, "box-api", "init", "golden", reader} {
		cs = append(cs, Container{Part: p, Name: "moor-1-" + string(p), Key: k, State: "exited"})
	}
	tasks := tasksOf(cs)
	if len(tasks) != 1 {
		t.Fatalf("%d tasks, want 1", len(tasks))
	}
	var got []Part
	for _, c := range tasks[0].Containers {
		got = append(got, c.Part)
	}
	slices.Sort(got)
	want := []Part{Box, "box-api", BoxProxy, Desk, DeskProxy, Relay}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the task lists %v, want its parts %v", got, want)
	}
}

// A stop that races a start can leave a one-shot container the start ran after the stop's sweep, holding the task's
// volumes. The task stays listed until a later stop removes it, or nothing would ever stop it again.
func TestATaskWithOnlyAOneShotContainerLeftIsListedWithNoParts(t *testing.T) {
	k := Key{Task: "2", Run: 1, Gen: 1}
	tasks := tasksOf([]Container{{Part: reader, Name: "moor-2-" + string(reader), Key: k, State: "created"}})
	if len(tasks) != 1 || tasks[0].Key != k || len(tasks[0].Containers) != 0 {
		t.Fatalf("the host lists %+v, want task 2 with no parts", tasks)
	}
}
