package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// memRig is a machine with one free slot and one queued task.
func memRig(t *testing.T) *keepRig {
	t.Helper()
	k := newKeepRig(t)
	k.h.slots = 1
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	return k
}

func (k *keepRig) place() {
	k.t.Helper()
	if err := k.h.place(context.Background()); err != nil {
		k.t.Fatal(err)
	}
	k.h.wg.Wait()
}

func TestATaskStaysQueuedWithOneNoteWhileTheMachineIsShortOfMemory(t *testing.T) {
	k := memRig(t)
	k.link.mem = 2 << 30
	k.place()
	k.place()
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("with 2 GiB available the task is %s, want queued", got.State)
	}
	if n := k.link.count(wire.KindTaskStart); n != 0 {
		t.Fatalf("%d starts sent to a machine short of memory", n)
	}
	if n := k.notes("t1", domain.PhaseLowMemory); n != 1 {
		t.Fatalf("the task has %d low-memory notes after two placements, want one: %+v", n, k.mem.Events("t1"))
	}

	k.link.mem = 8 << 30
	k.place()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("with 8 GiB available the task is %s, want running", got.State)
	}
}

func TestARunnerThatCannotReportMemoryStillTakesTasksAndIsAskedOnce(t *testing.T) {
	k := memRig(t)
	k.link.reportErr = &wire.Error{Code: wire.CodeUnknownOp, Msg: string(wire.KindRunnerReport)}
	k.place()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("on a runner before the report the task is %s, want running", got.State)
	}
	if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: "t2", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.h.slots = 2
	k.place()
	if n := k.link.count(wire.KindRunnerReport); n != 1 {
		t.Fatalf("the runner was asked for its memory %d times, want once", n)
	}
}
