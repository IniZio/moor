package main

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A thread whose Box was stopped before its task gave up its slot says so; one whose Boxes sleep says what it said idle.
func TestAThreadsStatusSaysItsBoxesAreStoppedOnlyWhenABoxIs(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		stopped bool
		words   string
	}{
		"asleep":  {false, "Idle: mention @moor here to continue"},
		"stopped": {true, "Idle: its Boxes are stopped, and a mention of @moor here starts them again"},
	} {
		w := newWakeRigOn(t, linesRig(t))
		w.lineOf()
		w.turnEnds(1)
		if c.stopped {
			w.report(task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxStopped})
		}
		w.clock.Advance(domain.ParkAfter)
		w.sweep()
		if got := w.lineOf(); !strings.Contains(got, " · "+c.words+" · ") {
			t.Errorf("%s: status %q, want it to say %q", name, got, c.words)
		}
	}
}
