package machine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func swapOf(gib uint64) *uint64 {
	v := gib << 30
	return &v
}

func asleepRig(t *testing.T) *keepRig {
	t.Helper()
	k := boxRig(t, wire.ProtoBox)
	k.taskOn("t2")
	k.link.parts["t2"] = slices.Clone(upParts)
	k.end("t1")
	k.end("t2")
	for _, id := range []domain.TaskID{"t2", "t1"} {
		k.fallAsleep(id)
		k.clock.Advance(time.Hour)
	}
	return k
}

func (k *keepRig) fallAsleep(id domain.TaskID) {
	k.t.Helper()
	k.link.parts[string(id)][1].State = "paused"
	text := domain.NoteText(domain.PhaseBoxAsleep, "24 MB in memory, 333 MB in swap")
	if _, err := k.svc.Report(context.Background(), id, task.Report{Kind: task.Noted, Run: 1, Text: text}); err != nil {
		k.t.Fatal(err)
	}
}

func (k *keepRig) stopRows(id domain.TaskID) []string {
	return append(k.boxNotes(id), k.boxStates(id)...)
}

func TestSwapFloorStopsLongestAsleep(t *testing.T) {
	k := asleepRig(t)
	k.link.swap = swapOf(2)
	k.reconcile()
	if !slices.Equal(k.link.stops, []string{"t2"}) {
		t.Fatalf("box.stop went to %v on the first tick, want only t2, which slept longest", k.link.stops)
	}
	k.reconcile()
	if !slices.Equal(k.link.stops, []string{"t2", "t1"}) {
		t.Fatalf("box.stop went to %v after the second tick, want t2 then t1", k.link.stops)
	}
	k.reconcile()
	if len(k.link.stops) != 2 {
		t.Fatalf("box.stop went to %v once nothing slept", k.link.stops)
	}

	ref := boxRig(t, wire.ProtoBox)
	ref.end("t1")
	ref.reconcile()
	want := ref.stopRows("t1")
	if len(want) != 2 {
		t.Fatalf("a done task's stop left rows %q, want a note and a row", want)
	}
	for _, id := range []domain.TaskID{"t1", "t2"} {
		if got := k.stopRows(id); !slices.Equal(got, want) {
			t.Errorf("the rows of %s after the floor stopped its Box are %q, want %q as a done task's stop leaves", id, got, want)
		}
	}
}

// The default floor stopping a sleeper under it is TestSwapFloorStopsLongestAsleep.
func TestAPortalToldToHoldNoSwapFreeStopsNoSleeperForSwap(t *testing.T) {
	k := asleepRig(t)
	k.h.c.cfg.SwapFloor = new(uint64(0))
	k.link.swap = swapOf(1)
	for range 3 {
		k.reconcile()
	}
	if len(k.link.stops) != 0 {
		t.Fatalf("box.stop went to %v with 1 GiB of swap free under a floor of zero", k.link.stops)
	}
}

func TestSleepersAboveBothFloorsStayAsleep(t *testing.T) {
	k := asleepRig(t)
	k.link.swap = swapOf(6)
	for range 3 {
		k.reconcile()
	}
	if len(k.link.stops) != 0 {
		t.Fatalf("box.stop went to %v with 6 GiB of swap and 16 GiB of memory free", k.link.stops)
	}
	if n := k.link.count(wire.KindRunnerReport); n != 3 {
		t.Fatalf("the runner was asked its report %d times in three ticks with Boxes asleep, want each tick", n)
	}
}

func TestAMemoryShortHostStopsALongestAsleepBoxWhateverItsSwap(t *testing.T) {
	for name, swap := range map[string]*uint64{"plenty of swap": swapOf(30), "no swap told": nil} {
		k := asleepRig(t)
		k.link.swap = swap
		k.link.mem = 2 << 30
		k.reconcile()
		if !slices.Equal(k.link.stops, []string{"t2"}) {
			t.Errorf("%s: box.stop went to %v with 2 GiB of memory, want t2", name, k.link.stops)
		}
	}
}

func TestARunnerThatTellsNoSwapIsNeverShortOfIt(t *testing.T) {
	k := asleepRig(t)
	k.link.swap = nil
	k.reconcile()
	if len(k.link.stops) != 0 {
		t.Fatalf("box.stop went to %v, from a runner that tells no swap", k.link.stops)
	}
	if k.link.count(wire.KindRunnerReport) != 1 {
		t.Fatalf("the runner was asked its report %d times, want once", k.link.count(wire.KindRunnerReport))
	}
}

func TestTheRunnerIsAskedItsHostOnlyWhileABoxSleeps(t *testing.T) {
	k := boxRig(t, wire.ProtoBox)
	k.link.swap = swapOf(0)
	k.reconcile()
	k.reconcile()
	if n := k.link.count(wire.KindRunnerReport); n != 0 {
		t.Fatalf("the runner was asked its report %d times with no Box asleep, want none", n)
	}
	k.end("t1")
	k.fallAsleep("t1")
	k.reconcile()
	if n := k.link.count(wire.KindRunnerReport); n != 1 {
		t.Fatalf("the runner was asked its report %d times in a tick with a Box asleep, want once", n)
	}
	if !slices.Equal(k.link.stops, []string{"t1"}) {
		t.Fatalf("box.stop went to %v, want t1", k.link.stops)
	}
}
