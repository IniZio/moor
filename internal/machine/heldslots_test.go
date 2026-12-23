package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// queueHolding queues a task of a saved task whose tasks hold n Boxes at once.
func (k *keepRig) queueHolding(id domain.TaskID, n int) {
	k.t.Helper()
	in := task.EventInput{
		ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Spec: domain.Spec{Name: "check", File: "specs/check.yaml"},
		Event: domain.Event{Source: "github", Group: domain.EventGroup("pr-" + id), Rev: "r1"}, Prompt: "p", Boxes: n,
	}
	if _, err := k.svc.StartByEvent(context.Background(), in); err != nil {
		k.t.Fatal(err)
	}
}

// runHolding runs on r1 a task that holds n Boxes, with only its main Box up.
func (k *keepRig) runHolding(id domain.TaskID, n int) {
	k.t.Helper()
	k.queueHolding(id, n)
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := k.svc.Report(context.Background(), id, r); err != nil {
			k.t.Fatal(err)
		}
	}
	k.link.held = append(k.link.held, string(id))
	k.link.parts[string(id)] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box", State: "running"}}
}

// holdRig is a machine of slots that places queued tasks, whose store counts slots as the real one does.
func holdRig(t *testing.T, slots int) *keepRig {
	t.Helper()
	k := newKeepRig(t).wide(slots)
	k.link.parts = map[string][]wire.ListedPart{}
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	return k
}

func TestAQueuedTaskThatHoldsTwoSlotsWaitsForTwoFreeSlots(t *testing.T) {
	k := holdRig(t, 2)
	k.taskOn("a1")
	k.queueHolding("q1", 2)
	k.place()
	if got := k.load("q1"); got.State != domain.Queued || k.link.started("q1") {
		t.Fatalf("q1, which holds two slots, is %s on a machine with one free slot, want queued", got.State)
	}
	k.end("a1")
	k.place()
	if !k.link.started("q1") {
		t.Fatalf("q1 is %s once two slots are free, want started", k.load("q1").State)
	}
}

func TestAOneSlotTaskQueuedAfterATwoSlotTaskDoesNotStartAheadOfIt(t *testing.T) {
	k := holdRig(t, 2)
	k.taskOn("a1")
	k.queueHolding("q1", 2)
	k.queueHolding("q2", 1)
	k.place()
	if k.link.started("q2") || k.link.started("q1") {
		t.Fatal("with one free slot a task started ahead of q1, which holds two")
	}
	k.end("a1")
	k.place()
	if !k.link.started("q1") || k.link.started("q2") {
		t.Fatalf("once two slots freed: q1 started %v, q2 started %v, want only q1", k.link.started("q1"), k.link.started("q2"))
	}
}

// twoSlotRig is three slots: a task A that holds two and runs only its main Box, and t1, which holds one.
func twoSlotRig(t *testing.T) *keepRig {
	t.Helper()
	k, _ := namedRig(t)
	k.h.slots = 3
	k.link.parts["t1"] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box", State: "running"}}
	k.runHolding("a1", 2)
	return k
}

func TestAQueuedTaskWaitsWhileATaskHoldsASlotForABoxThatDoesNotRunYet(t *testing.T) {
	k := twoSlotRig(t)
	k.queueHolding("q1", 1)
	k.reconcile()
	k.place()
	if got := k.load("q1"); got.State != domain.Queued || k.link.started("q1") {
		t.Fatalf("q1 is %s while a1 holds two slots and t1 one of three, want queued", got.State)
	}
}

func TestATaskStartsABoxInsideTheSlotsItHolds(t *testing.T) {
	k := twoSlotRig(t)
	out, err := k.h.c.EnsureBox(context.Background(), "a1", "base", false, "")
	if err != nil || out.Result == BoxStartFailed {
		t.Fatalf("a1's Box base inside the two slots it holds: %+v, %v, want started", out, err)
	}
}

func TestATaskStartsABoxInsideTheSlotsItHoldsOnAMachineWithMoreSlotsTakenThanItHas(t *testing.T) {
	k := twoSlotRig(t)
	k.h.slots = 2
	out, err := k.h.c.EnsureBox(context.Background(), "a1", "base", false, "")
	if err != nil || out.Result == BoxStartFailed {
		t.Fatalf("a1's Box base inside the two slots it holds, with three taken of two: %+v, %v, want started", out, err)
	}
}

func TestATaskIsRefusedABoxBeyondWhatItHoldsWhenTheSlotsAreHeld(t *testing.T) {
	k := twoSlotRig(t)
	out := k.ensureNamed("api", false)
	want := "this machine has no free slot for Box api: its 3 slots are held by 2 running tasks. A saved task that needs more than one Box at once declares it with the boxes key, as in \"boxes: 2\""
	if out.Result != BoxStartFailed || out.Reason != want {
		t.Fatalf("t1's second Box got %+v, want refused: %q", out, want)
	}
}

func TestTheRefusalNamesARunningBoxOfATaskThatHoldsNoSlot(t *testing.T) {
	k, _ := keptRig(t)
	k.taskOn("t2")
	k.link.parts["t2"] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box", State: "running"}}
	k.link.parts["k0"] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box", State: "exited"}, {Name: "box-api", State: "running"}}
	out := k.ensureNamed("web", false)
	want := "this machine has no free slot for Box web: its 3 slots are held by 2 running tasks and 1 more running Box. A saved task that needs more than one Box at once declares it with the boxes key, as in \"boxes: 2\""
	if out.Result != BoxStartFailed || out.Reason != want {
		t.Fatalf("t1's second Box got %+v, want refused: %q", out, want)
	}
}

func TestATaskThatHoldsMoreSlotsThanTheMachineHasIsNotedAndTheNextOneStarts(t *testing.T) {
	k := holdRig(t, 3)
	k.queueHolding("q1", 4)
	k.queueHolding("q2", 1)
	k.place()
	if got := k.load("q1"); got.State != domain.Queued || k.link.started("q1") {
		t.Fatalf("q1, which holds four, is %s on a machine of three slots, want queued", got.State)
	}
	if n := k.notes("q1", domain.PhaseQueuedForMachine); n != 1 {
		t.Fatalf("q1 has %d notes of %q, want one", n, domain.PhaseQueuedForMachine)
	}
	if !k.link.started("q2") {
		t.Fatal("q2 did not start after the task the machine passed")
	}
}

func TestAWaitingTaskThatHoldsTwoWakesOnlyWhenTwoSlotsAreFree(t *testing.T) {
	k := holdRig(t, 2)
	k.h.c.cfg.StartsEnded = func(context.Context, domain.TaskID) (string, bool, error) {
		return domain.StartsEndedPrefix + " Docs #t2 done, no result published.", true, nil
	}
	k.runHolding("a1", 2)
	if _, err := k.svc.WaitForStarted(context.Background(), "a1"); err != nil {
		t.Fatal(err)
	}
	k.taskOn("b1")
	k.place()
	if got := k.load("a1"); !got.WaitsForStarted() {
		t.Fatalf("a1, which holds two, is %s while b1 holds one of two slots, want still waiting", got.State)
	}
	k.end("b1")
	k.place()
	if got := k.load("a1"); got.State != domain.Running {
		t.Fatalf("a1 is %s once two slots are free, want running", got.State)
	}
}

func TestTheCountOfOneSlotTasksIsTheRunningTasksAndTheirOtherRunningBoxes(t *testing.T) {
	up := func(id string, parts ...wire.ListedPart) wire.ListedTask {
		return wire.ListedTask{Fence: wire.Fence{Task: id, Run: 1}, Parts: append([]wire.ListedPart{{Name: "desk", State: "running"}}, parts...)}
	}
	box := func(name, state string) wire.ListedPart { return wire.ListedPart{Name: name, State: state} }
	run := func(id string) domain.Task { return domain.Task{ID: domain.TaskID(id), State: domain.Running} }
	for _, c := range []struct {
		name    string
		holders []domain.Task
		listed  []wire.ListedTask
		want    int
	}{
		{"none", nil, nil, 0},
		{"a running task with its main Box", []domain.Task{run("r")}, []wire.ListedTask{up("r", box("box", "running"))}, 1},
		{"a starting task not listed yet", []domain.Task{run("s")}, nil, 1},
		{"a running task with two more Boxes", []domain.Task{run("r")}, []wire.ListedTask{up("r", box("box", "running"), box("box-api", "running"), box("box-web", "running"))}, 3},
		{"a kept task with a stopped Box", []domain.Task{run("r")}, []wire.ListedTask{up("r", box("box", "running")), up("k", box("box", "exited"), box("box-api", "exited"))}, 1},
		{"a waiting task with a running Box", []domain.Task{run("r")}, []wire.ListedTask{up("r"), up("w", box("box", "exited"), box("box-web", "running"))}, 2},
		{"a kept task with a running extra Box", []domain.Task{run("r"), run("s")}, []wire.ListedTask{up("r", box("box-db", "running")), up("k", box("box-api", "running"))}, 4},
	} {
		if got := slotsTaken(c.holders, c.listed); got != c.want {
			t.Errorf("%s: %d slots taken, want %d", c.name, got, c.want)
		}
	}
}
