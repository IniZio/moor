package machine

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func procs(n float64) *float64 { return &n }

func TestATaskStaysQueuedWithOneNoteWhileTheMachineIsShortOfProcessors(t *testing.T) {
	k := memRig(t)
	k.link.cpu = procs(1.15)
	k.place()
	k.place()
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("with 1.15 processors free the task is %s, want queued", got.State)
	}
	if n := k.link.count(wire.KindTaskStart); n != 0 {
		t.Fatalf("%d starts sent to a machine short of processors", n)
	}
	if n := k.notes("t1", domain.PhaseLowCPU); n != 1 {
		t.Fatalf("the task has %d low-processor notes after two placements, want one: %+v", n, k.mem.Events("t1"))
	}
	if n := k.notes("t1", domain.PhaseLowMemory); n != 0 {
		t.Fatalf("the task has %d low-memory notes on a host with memory to spare", n)
	}
	if n := k.link.count(wire.KindRunnerReport); n != 2 {
		t.Fatalf("the runner was asked %d times in two placements, want one report each", n)
	}

	k.link.cpu = procs(2)
	k.place()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("with 2 processors free the task is %s, want running", got.State)
	}
}

func TestAHostWithNoProcessorFreeHoldsTheTask(t *testing.T) {
	k := memRig(t)
	k.link.cpu = procs(0)
	k.place()
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("with no processor free the task is %s, want queued", got.State)
	}
}

func TestAMachineWhoseProcessorsAreNotKnownTakesTheTask(t *testing.T) {
	k := memRig(t)
	k.place()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("with free processors not known the task is %s, want running", got.State)
	}
	if n := k.notes("t1", domain.PhaseLowCPU); n != 0 {
		t.Fatalf("the task has %d low-processor notes, want none", n)
	}
}

func TestAMachineShortOfMemoryAndProcessorsSaysMemoryFirst(t *testing.T) {
	k := memRig(t)
	k.link.mem, k.link.cpu = 2<<30, procs(0.5)
	k.place()
	if k.notes("t1", domain.PhaseLowMemory) != 1 || k.notes("t1", domain.PhaseLowCPU) != 0 {
		t.Fatalf("want the memory note alone: %+v", k.mem.Events("t1"))
	}
}

func TestAMachineTakesTheTaskWhenItsPortalHoldsNoneForProcessors(t *testing.T) {
	k := memRig(t)
	k.h.c.cfg.CPUFloor = new(0)
	k.link.cpu = procs(0.5)
	k.place()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("with a floor of zero and 0.5 processors free the task is %s, want running", got.State)
	}
	if n := k.notes("t1", domain.PhaseLowCPU); n != 0 {
		t.Fatalf("the task has %d low-processor notes under a floor of zero, want none", n)
	}
}

func TestAHigherFloorHoldsTheTaskAndNamesItself(t *testing.T) {
	k := memRig(t)
	k.h.c.cfg.CPUFloor = new(4)
	k.link.cpu = procs(3)
	k.place()
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("with 3 processors free under a floor of 4 the task is %s, want queued", got.State)
	}
	if got := k.noteTexts("t1"); len(got) != 1 || got[0] != "queued for processors: r1 has under 4 processors free" {
		t.Fatalf("notes = %q", got)
	}
}
