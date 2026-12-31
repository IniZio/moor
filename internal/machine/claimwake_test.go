package machine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// wakeRig is r1 of slots slots, linked here with a runner that reads TaskStart.In, and kai's Box api asleep on it with
// its main Box paused, so the Box holds no slot.
func wakeRig(t *testing.T, slots int) (*keepRig, domain.Box) {
	t.Helper()
	k := holdRig(t, slots)
	k.h.proto = wire.ProtoClaim
	k.link.flip = true
	t.Cleanup(k.h.c.hold(k.h))
	b := k.holdBox("api", domain.HeldBoxAsleep, "")
	k.link.held = append(k.link.held, string(b.Key))
	k.link.parts[string(b.Key)] = []wire.ListedPart{{Name: "box", State: "paused"}}
	return k, b
}

func TestAStartInAnAsleepHeldBoxWakesItAndSendsOneStartInIt(t *testing.T) {
	k, b := wakeRig(t, 1)
	k.queueIn("t1", b.Key)
	k.h.c.TakeBoxes(context.Background(), "r1")
	k.h.wg.Wait()
	k.place()
	k.place()
	if n := k.link.count(wire.KindBoxStart); n != 1 || k.link.boxState(string(b.Key)) != "running" {
		t.Fatalf("%d box.start with the Box %s, want one wake", n, k.link.boxState(string(b.Key)))
	}
	if starts := k.startsOf("t1"); len(starts) != 1 || !inBoxStart(starts[0], b.Key) {
		t.Fatalf("t1 was sent %+v, want one start in Box api", starts)
	}
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxRunning || got.Task != "t1" {
		t.Errorf("Box api reads %s with task %q, want running with t1", got.State, got.Task)
	}
}

func TestATaskStartsInABoxItsOwnerPutToSleep(t *testing.T) {
	k, b := wakeRig(t, 1)
	if err := k.mem.MoveBox(context.Background(), b.Key, domain.HeldBoxAsleep, domain.HeldBoxAsleep, domain.SleptByHand, k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	k.queueIn("t1", b.Key)
	k.place()
	k.place()
	if starts := k.startsOf("t1"); len(starts) != 1 || !inBoxStart(starts[0], b.Key) || k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Fatalf("t1 was sent %+v with the Box %s, want one start in the woken Box", starts, k.heldState(b.Key))
	}
}

func TestAStartInAnAsleepBoxOnAFullHostWaitsFirstInLineWithTheSentence(t *testing.T) {
	k, b := wakeRig(t, 2)
	k.taskOn("a1")
	k.taskOn("a2")
	k.queueHolding("q1", 1)
	k.clock.Advance(time.Second)
	k.queueIn("t1", b.Key)
	k.place()
	k.place()
	want := domain.NoteText(domain.PhaseQueuedForMachine, "No free slot to wake Box api. r1's 2 slots are held by 2 running tasks. This task starts once a slot is free.")
	if got := k.load("t1"); got.State != domain.Queued || countOf(k.noteTexts("t1"), want) != 1 || k.link.count(wire.KindBoxStart) != 0 {
		t.Fatalf("t1 is %s with notes %q after %d box.start, want queued with one note %q", got.State, k.noteTexts("t1"), k.link.count(wire.KindBoxStart), want)
	}
	k.end("a1")
	k.place()
	if starts := k.startsOf("t1"); len(starts) != 1 || !inBoxStart(starts[0], b.Key) || k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Fatalf("t1 was sent %+v with the Box %s once a slot freed, want one start in the woken Box", starts, k.heldState(b.Key))
	}
	if k.link.started("q1") {
		t.Error("q1, queued before t1, took the freed slot ahead of t1's wake")
	}
}

func TestAWakeTheRunnerRefusesFailsTheTaskWithTheReasonAndFreesTheBox(t *testing.T) {
	k, b := wakeRig(t, 1)
	k.link.boxErr = &wire.Error{Code: wire.CodeRefused, Msg: "the disk is full"}
	k.queueIn("t1", b.Key)
	k.place()
	k.pass()
	const want = "Box api could not wake: the disk is full"
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != want || len(k.startsOf("t1")) != 0 {
		t.Fatalf("t1 is %s, %q, with %d starts, want failed with %q", got.State, got.Failure, len(k.startsOf("t1")), want)
	}
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxAsleep || got.Reason != "the disk is full" || got.Task != "" {
		t.Errorf("Box api reads %s, %q, task %q, want asleep with the reason and given back", got.State, got.Reason, got.Task)
	}
}

func TestTwoStartsInOneAsleepBoxAtOnceGiveItToOneTask(t *testing.T) {
	k, b := wakeRig(t, 2)
	k.queueIn("t1", b.Key)
	k.queueIn("t2", b.Key)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { k.h.c.TakeBoxes(context.Background(), "r1") })
	}
	wg.Go(func() { _ = k.h.place(context.Background()) })
	wg.Wait()
	k.h.wg.Wait()
	k.place()
	got, _ := k.boxRow(b.Key)
	if n := len(k.startsOf("t1")) + len(k.startsOf("t2")); n != 1 || got.Task != "t1" || got.Holds != b.Holds+1 || k.link.count(wire.KindBoxStart) != 1 {
		t.Fatalf("%d starts and %d box.start, Box api reads %q with holds %d, want t1 alone to wake and take it once", n, k.link.count(wire.KindBoxStart), got.Task, got.Holds)
	}
	if got := k.load("t2"); got.State != domain.Queued {
		t.Errorf("t2 is %s, want queued", got.State)
	}
}

func TestAGiveBackCountsAsUseOfTheBox(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.place()
	k.listDesk("t1")
	k.clock.Advance(3 * time.Hour)
	k.end("t1")
	k.pass()
	if got, _ := k.boxRow(b.Key); got.Task != "" || !got.UsedAt.Equal(k.clock.Now()) {
		t.Fatalf("Box api given back reads task %q used at %v, want none and used now, %v", got.Task, got.UsedAt, k.clock.Now())
	}
}

func TestAWakeTheHostDidNotDoLeavesTheTaskQueuedInTheAsleepBox(t *testing.T) {
	for _, code := range []wire.Code{wire.CodeBusy, wire.CodeCancelled} {
		t.Run(string(code), func(t *testing.T) { wakeNotDone(t, code) })
	}
}

func wakeNotDone(t *testing.T, code wire.Code) {
	t.Helper()
	k, b := wakeRig(t, 1)
	k.link.boxErr = &wire.Error{Code: code, Msg: "not now"}
	k.queueIn("t1", b.Key)
	k.place()
	k.pass()
	k.place()
	want := domain.NoteText(domain.PhaseQueuedForMachine, "Box api did not wake this time, as its host did not start it. The task starts once the Box wakes.")
	if got := k.load("t1"); got.State != domain.Queued || len(k.startsOf("t1")) != 0 || countOf(k.noteTexts("t1"), want) != 1 {
		t.Fatalf("t1 is %s with %d starts and notes %q, want queued with no start and one note %q", got.State, len(k.startsOf("t1")), k.noteTexts("t1"), want)
	}
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxAsleep || got.Task != "t1" {
		t.Fatalf("Box api reads %s with task %q, want asleep and still t1's", got.State, got.Task)
	}
	k.link.boxErr = nil
	k.place()
	if starts := k.startsOf("t1"); len(starts) != 1 || !inBoxStart(starts[0], b.Key) || k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Fatalf("t1 was sent %+v with the Box %s once the host answered, want one start in the woken Box", starts, k.heldState(b.Key))
	}
}

func TestAWakingBoxHoldsItsSlotWhileItsHostStartsIt(t *testing.T) {
	ctx := context.Background()
	k, b := wakeRig(t, 1)
	room := &domain.Room{Slots: 1, Free: 1, Proto: wire.ProtoClaim}
	k.h.c.cfg.Store = roomed{Store: k.h.c.cfg.Store, m: domain.Machine{ID: "r1", Name: "engine-03", PubKey: []byte{1}, Holder: "p1", HeardAt: k.clock.Now(), Room: room}}
	web := k.holdBox("web", domain.HeldBoxAsleep, "")
	k.link.parts[string(web.Key)] = []wire.ListedPart{{Name: "box", State: "paused"}}
	var during error
	k.h.link = &startingLink{fakeLink: k.link, during: func() { during = k.h.c.WakeBox(ctx, web.Key) }}
	if err := k.h.c.WakeBox(ctx, b.Key); err != nil {
		t.Fatal(err)
	}
	var refused domain.BoxRefusal
	if want := "No free slot to wake Box web. engine-03's 1 slot is held by other work."; !errors.As(during, &refused) || string(refused) != want {
		t.Fatalf("a wake of Box web while Box api starts on a host with one free slot: %v, want %q", during, want)
	}
}

// startingLink runs during, once, while the first box.start is under way.
type startingLink struct {
	*fakeLink
	during func()
}

func (l *startingLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if during := l.during; op == wire.KindBoxStart && during != nil {
		l.during = nil
		during()
	}
	return l.fakeLink.Open(ctx, op, body, out)
}
