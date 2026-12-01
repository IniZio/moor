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
