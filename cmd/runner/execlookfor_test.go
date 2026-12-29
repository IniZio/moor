package main

import (
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// TestTheLookAtABoxAsksOnlyAfterTheCommandsThatStillRun ends one of three commands past their calls and, once its end
// is told, counts what each look names: the two still running, never the one whose end the runner keeps.
func TestTheLookAtABoxAsksOnlyAfterTheCommandsThatStillRun(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	ns := []int{outlive(t, g, s, start, "make e2e"), outlive(t, g, s, start, "make lint"), outlive(t, g, s, start, "make build")}
	awaitExecs(t, g.ctx, lines, execIs("web", ns[0], wire.ExecRunning), execIs("web", ns[1], wire.ExecRunning), execIs("web", ns[2], wire.ExecRunning))
	g.host.endExec("web", ns[0], 0, nil)
	awaitExecs(t, g.ctx, lines, execIs("web", ns[0], wire.ExecEnded))
	g.host.forgetAsked()
	time.Sleep(2500 * time.Millisecond)
	asked := g.host.askedAfter()
	if len(asked) == 0 {
		t.Fatal("2.5 s of watching two commands made no look at their Box")
	}
	for _, only := range asked {
		if !slices.Equal(only, ns[1:]) {
			t.Fatalf("a look asked after execs %v, want %v, the two still running", only, ns[1:])
		}
	}
}
