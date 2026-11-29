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
