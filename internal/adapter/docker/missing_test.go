package docker

import (
	"slices"
	"testing"
)

func TestATaskNamesThePartsTheHostHasNoContainerFor(t *testing.T) {
	got := Task{Containers: []Container{{Part: Desk}, {Part: Box, State: "exited"}}}.Missing()
	if want := []Part{BoxProxy, Relay, DeskProxy}; !slices.Equal(got, want) {
		t.Errorf("missing = %v, want %v", got, want)
	}
}

func TestATaskWithNoBoxYetMissesNothing(t *testing.T) {
	got := Task{Containers: []Container{{Part: BoxProxy}, {Part: Relay}, {Part: DeskProxy}, {Part: Desk}}}.Missing()
	if len(got) != 0 {
		t.Errorf("missing = %v, want none: a task starts with no Box", got)
	}
}
