package docker

import (
	"slices"
	"testing"
)

// A Box start runs one-shot containers under the task's labels. One caught between its exit and its removal is no part
// of the task: listed as one, it reads as a part that exited, and the portal fails the running task.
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
