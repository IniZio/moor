package machine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var upParts = []wire.ListedPart{{Name: "boxproxy", State: "running"}, {Name: "box", State: "running"}, {Name: "desk", State: "running"}}

// boxRig is a keep rig whose runner speaks proto and lists its task's parts, flipping the Box on box.stop and box.start.
func boxRig(t *testing.T, proto int) *keepRig {
	t.Helper()
	k := newKeepRig(t)
	k.h.proto = proto
	k.link.parts = map[string][]wire.ListedPart{}
	k.link.flip = true
	k.taskOn("t1")
	k.link.parts["t1"] = append([]wire.ListedPart(nil), upParts...)
	return k
}

func (k *keepRig) boxNotes(id domain.TaskID) []string {
	var out []string
	for _, r := range k.mem.Events(id) {
		if r.Kind == domain.KindNote && strings.Contains(string(r.Data), "box st") {
			phase, _ := domain.NotePhase(strings.TrimSuffix(strings.TrimPrefix(string(r.Data), `{"text":"`), `"}`))
			out = append(out, phase)
		}
	}
	return out
}

func TestADoneTaskHasItsBoxStoppedOnceAndKeepsItsOtherContainers(t *testing.T) {
	k := boxRig(t, wire.ProtoBox)
	k.reconcile()
	if n := k.link.count(wire.KindBoxStop); n != 0 {
		t.Fatalf("a running task's Box was stopped %d times", n)
	}
	k.end("t1")
	k.reconcile()
	k.reconcile()
	if n := k.link.count(wire.KindBoxStop); n != 1 {
		t.Fatalf("box.stop sent %d times, want once: the second tick lists the Box stopped", n)
	}
	if got := k.load("t1").State; got != domain.Done {
		t.Fatalf("the task is %s after its Box stopped", got)
	}
	if k.link.count(wire.KindTaskStop) != 0 || len(k.link.rels) != 0 {
		t.Fatal("stopping the Box removed the task's containers")
	}
	if got := k.boxNotes("t1"); len(got) != 1 || got[0] != domain.PhaseBoxStopped {
		t.Fatalf("box notes %q, want one stopped", got)
	}
}

func TestAFailedTaskKeepsItsBoxRunning(t *testing.T) {
	k := boxRig(t, wire.ProtoBox)
	k.link.parts["t1"][1].State = "exited"
	k.reconcile()
	k.link.parts["t1"][1].State = "running"
	if got := k.load("t1").State; got != domain.Failed {
		t.Fatalf("the task is %s", got)
	}
	k.reconcile()
	if n := k.link.count(wire.KindBoxStop); n != 0 {
		t.Fatalf("a failed task's Box was stopped %d times", n)
	}
}

func TestARunnerWithoutBoxOpsLeavesADoneTaskDoneWithItsBoxRunning(t *testing.T) {
	old := boxRig(t, wire.ProtoWarm)
	old.end("t1")
	old.reconcile()
	if n := old.link.count(wire.KindBoxStop); n != 0 {
		t.Fatalf("a runner of protocol %d was sent box.stop %d times", wire.ProtoWarm, n)
	}
	unknown := boxRig(t, wire.ProtoBox)
	unknown.link.boxErr = &wire.Error{Code: wire.CodeUnknownOp, Msg: "box.stop"}
	unknown.end("t1")
	for range 3 {
		unknown.reconcile()
	}
	if n := unknown.link.count(wire.KindBoxStop); n != 1 {
		t.Fatalf("a runner that does not know box.stop was asked %d times, want once", n)
	}
	for _, k := range []*keepRig{old, unknown} {
		if got := k.load("t1").State; got != domain.Done {
			t.Fatalf("the task is %s", got)
		}
	}
	started, release, err := unknown.h.c.Wake(context.Background(), "t1")
	release()
	if err != nil || started || unknown.link.count(wire.KindBoxStart) != 0 {
		t.Fatalf("waking on a runner without box ops: %v, %v, %d starts", started, err, unknown.link.count(wire.KindBoxStart))
	}
}

func TestAWakeStartsTheBoxAndNoTickStopsItUntilItIsReleased(t *testing.T) {
	k := boxRig(t, wire.ProtoBox)
	defer k.h.c.hold(k.h)()
	k.end("t1")
	k.reconcile()
	started, release, err := k.h.c.Wake(context.Background(), "t1")
	if err != nil || !started {
		t.Fatalf("wake: %v, %v", started, err)
	}
	k.reconcile()
	if n := k.link.count(wire.KindBoxStop); n != 1 {
		t.Fatalf("a tick stopped the Box while the steer held it: %d stops", n)
	}
	release()
	k.clock.Advance(time.Second)
	k.reconcile()
	if n := k.link.count(wire.KindBoxStop); n != 2 {
		t.Fatalf("a woken Box of a task no steer reopened was not stopped again: %d stops", n)
	}
	want := []string{domain.PhaseBoxStopped, domain.PhaseBoxStarting, domain.PhaseBoxStopped}
	if got := k.boxNotes("t1"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("box notes %q, want %q", got, want)
	}
}

func TestAReopenedTaskKeepsItsBoxAndStopsItAgainWhenDone(t *testing.T) {
	k := boxRig(t, wire.ProtoBox)
	defer k.h.c.hold(k.h)()
	k.end("t1")
	k.reconcile()
	started, release, err := k.h.c.Wake(context.Background(), "t1")
	if err != nil || !started {
		t.Fatalf("wake: %v, %v", started, err)
	}
	if _, err := k.svc.Steer(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	release()
	k.reconcile()
	if got := k.load("t1").State; got != domain.Running || k.link.count(wire.KindBoxStop) != 1 {
		t.Fatalf("the reopened task is %s after %d stops", got, k.link.count(wire.KindBoxStop))
	}
	k.end("t1")
	k.reconcile()
	if n := k.link.count(wire.KindBoxStop); n != 2 {
		t.Fatalf("the reopened task's Box was not stopped at done: %d stops", n)
	}
}
