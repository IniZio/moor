package machine

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// heldSleepRig is r1 linked here with one free slot of two, and kai's Box api made on it, running with its main Box listed.
func heldSleepRig(t *testing.T, after time.Duration) (*keepRig, domain.Box) {
	t.Helper()
	k, _ := makeRig(t, 1, wire.ProtoHeldBox)
	t.Cleanup(k.h.c.hold(k.h))
	k.link.flip = true
	b, err := k.h.c.MakeBoxFor(context.Background(), "kai", "api", after, domain.Repo{})
	if err != nil {
		t.Fatal(err)
	}
	k.pass()
	k.link.mu.Lock()
	k.link.held = append(k.link.held, string(b.Key))
	k.link.parts[string(b.Key)] = []wire.ListedPart{{Name: "box", State: "running"}}
	k.link.mu.Unlock()
	return k, b
}

// pass is one pass of the host's link, waited out with its background work.
func (k *keepRig) pass() {
	k.t.Helper()
	k.reconcile()
	k.h.wg.Wait()
}

func (k *keepRig) heldState(key domain.TaskID) domain.HeldBoxState {
	k.t.Helper()
	b, err := k.boxRow(key)
	if err != nil {
		k.t.Fatal(err)
	}
	return b.State
}

func TestAHeldBoxIdlePastItsSleepAfterSleepsOnAPassAndAQueuedTaskTakesItsSlot(t *testing.T) {
	fresh, _ := makeRig(t, 1, wire.ProtoHeldBox)
	if got, err := fresh.h.c.MakeBox(context.Background(), "kai", "web"); err != nil || got.SleepAfter != time.Hour {
		t.Fatalf("a new Box sleeps after %v, %v, want an hour", got.SleepAfter, err)
	}
	k, b := heldSleepRig(t, domain.DefaultSleepAfter)
	k.taskOn("a1")
	k.queueHolding("q1", 1)
	k.place()
	if k.link.started("q1") {
		t.Fatal("q1 started while a1 and Box api hold both slots")
	}
	k.clock.Advance(59 * time.Minute)
	k.pass()
	if n := k.link.count(wire.KindBoxSleep); n != 0 || k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Fatalf("after 59 minutes: %d box.sleep, row %s, want it running", n, k.heldState(b.Key))
	}
	k.clock.Advance(2 * time.Minute)
	k.pass()
	if n := k.link.count(wire.KindBoxSleep); n != 1 || k.heldState(b.Key) != domain.HeldBoxAsleep || k.link.boxState(string(b.Key)) != "paused" {
		t.Fatalf("after 61 minutes: %d box.sleep, row %s, Box %s, want one sleep and asleep", n, k.heldState(b.Key), k.link.boxState(string(b.Key)))
	}
	k.place()
	if !k.link.started("q1") {
		t.Fatal("q1 is still queued once Box api slept")
	}
}

func TestAHeldBoxInUseOrWithSleepAfterZeroDoesNotSleep(t *testing.T) {
	ctx := context.Background()
	k, used := heldSleepRig(t, time.Hour)
	k.clock.Advance(50 * time.Minute)
	k.h.c.BoxUsed(ctx, used.Key)
	k.clock.Advance(20 * time.Minute)
	k.pass()
	if n := k.link.count(wire.KindBoxSleep); n != 0 || k.heldState(used.Key) != domain.HeldBoxRunning {
		t.Errorf("a Box used 20 minutes ago: %d box.sleep, row %s, want it running", n, k.heldState(used.Key))
	}
	k, never := heldSleepRig(t, 0)
	k.clock.Advance(100 * time.Hour)
	k.pass()
	if n := k.link.count(wire.KindBoxSleep); n != 0 || k.heldState(never.Key) != domain.HeldBoxRunning {
		t.Errorf("a Box whose sleep_after is zero: %d box.sleep, row %s, want it running", n, k.heldState(never.Key))
	}
}

func TestUseIsWrittenAtMostOnceAMinute(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	first := k.clock.Now()
	k.h.c.BoxUsed(ctx, b.Key)
	k.clock.Advance(30 * time.Second)
	k.h.c.BoxUsed(ctx, b.Key)
	if got, _ := k.boxRow(b.Key); !got.UsedAt.Equal(first) {
		t.Fatalf("use 30 seconds after the first reads %v, want the first, %v", got.UsedAt, first)
	}
	k.clock.Advance(31 * time.Second)
	k.h.c.BoxUsed(ctx, b.Key)
	if got, _ := k.boxRow(b.Key); !got.UsedAt.Equal(k.clock.Now()) {
		t.Fatalf("use 61 seconds after the first reads %v, want %v", got.UsedAt, k.clock.Now())
	}
}

func TestTheOwnerPutsABoxToSleepAndStartsItTwiceAndNoOneElseMay(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	k.twice(k.h.c.SleepHeldBox)
	if n := k.link.count(wire.KindBoxSleep); n != 1 || k.heldState(b.Key) != domain.HeldBoxAsleep || k.link.boxState(string(b.Key)) != "paused" {
		t.Fatalf("after two sleeps: %d box.sleep, row %s, Box %s, want one and asleep", n, k.heldState(b.Key), k.link.boxState(string(b.Key)))
	}
	for _, act := range []func(context.Context, domain.Person, string) error{k.h.c.SleepHeldBox, k.h.c.StartHeldBox} {
		if err := act(ctx, "ann", "1"); !errors.Is(err, domain.ErrNotBoxOwner) {
			t.Errorf("ann acts on kai's Box: %v, want only its owner", err)
		}
	}
	k.twice(k.h.c.StartHeldBox)
	if n := k.link.count(wire.KindBoxStart); n != 1 || k.heldState(b.Key) != domain.HeldBoxRunning || k.link.boxState(string(b.Key)) != "running" {
		t.Fatalf("after two starts: %d box.start, row %s, Box %s, want one and running", n, k.heldState(b.Key), k.link.boxState(string(b.Key)))
	}
	k.clock.Advance(30 * time.Minute)
	k.pass()
	if k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Error("a Box started by hand 30 minutes ago slept")
	}
}

func TestSSHToABoxAsleepAfterNoUseWakesItThenEntersIt(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	k.clock.Advance(61 * time.Minute)
	k.pass()
	if k.heldState(b.Key) != domain.HeldBoxAsleep {
		t.Fatalf("after an hour with no use the row is %s, want asleep", k.heldState(b.Key))
	}
	linked := k.h.c.cfg.Store.(roomed)
	linked.m.HeardAt = k.clock.Now()
	k.h.c.cfg.Store = linked
	l := &sshLink{fakeLink: k.link}
	k.h.link = l
	if _, here, err := k.h.c.TermHolder(ctx, b.Key); err != nil || !here {
		t.Fatalf("the asleep Box's link: here %v, %v, want here", here, err)
	}
	if err := k.h.c.WakeBox(ctx, b.Key); err != nil {
		t.Fatal(err)
	}
	st, err := k.h.c.BoxSSH(ctx, b.Key, domain.MainBox, heldKey)
	if err != nil {
		t.Fatalf("ssh after the wake: %v", err)
	}
	_ = st.Close()
	start, ssh := slices.Index(k.link.ops, wire.KindBoxStart), slices.Index(k.link.ops, wire.KindBoxSSH)
	if start < 0 || ssh < start || k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Fatalf("ops %v with the row %s, want box.start, then box.ssh, running", k.link.ops, k.heldState(b.Key))
	}
}

// linkedSSH is the rig's host heard just now, with its link carrying ssh.
func (k *keepRig) linkedSSH() *sshLink {
	linked := k.h.c.cfg.Store.(roomed)
	linked.m.HeardAt = k.clock.Now()
	k.h.c.cfg.Store = linked
	l := &sshLink{fakeLink: k.link}
	k.h.link = l
	return l
}

// startedElsewhere is the rig's Box put to sleep, then started on a replica without the host's link, which moves the
// row only, as the host starts the Box on its link's next pass.
func (k *keepRig) startedElsewhere() {
	k.t.Helper()
	ctx := context.Background()
	k.linkedSSH()
	if err := k.h.c.SleepHeldBox(ctx, "kai", "api"); err != nil {
		k.t.Fatal(err)
	}
	if err := NewControl(k.h.c.cfg).StartHeldBox(ctx, "kai", "api"); err != nil {
		k.t.Fatal(err)
	}
}

func TestAStartOnTheReplicaWithoutTheLinkThenAnSSHGetsIntoTheStartedBox(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	k.startedElsewhere()
	if err := k.h.c.WakeBox(ctx, b.Key); err != nil {
		t.Fatalf("the ssh's wake on the replica with the link: %v", err)
	}
	st, err := k.h.c.BoxSSH(ctx, b.Key, domain.MainBox, heldKey)
	if err != nil {
		t.Fatalf("ssh after the start: %v", err)
	}
	_ = st.Close()
	if n := k.link.count(wire.KindBoxStart); n != 1 || k.link.boxState(string(b.Key)) != "running" {
		t.Fatalf("%d box.start with the Box %s, want the one start of the ssh and running", n, k.link.boxState(string(b.Key)))
	}
}

func TestAnExecAfterAStartOnTheReplicaWithoutTheLinkRunsInTheStartedBox(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	k.startedElsewhere()
	if _, err := k.h.c.BoxExec(ctx, b.Key, domain.MainBox, "make test"); err != nil {
		t.Fatalf("exec after the start: %v", err)
	}
	if n := k.link.count(wire.KindBoxStart); n != 1 || k.link.boxState(string(b.Key)) != "running" {
		t.Fatalf("%d box.start with the Box %s, want the one start of the exec and running", n, k.link.boxState(string(b.Key)))
	}
}

func TestAnSSHAndAnExecIntoABoxItsHostRunsSendItNoStart(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	k.linkedSSH()
	if err := k.h.c.WakeBox(ctx, b.Key); err != nil {
		t.Fatal(err)
	}
	st, err := k.h.c.BoxSSH(ctx, b.Key, domain.MainBox, heldKey)
	if err != nil {
		t.Fatalf("ssh: %v", err)
	}
	_ = st.Close()
	if _, err := k.h.c.BoxExec(ctx, b.Key, domain.MainBox, "make test"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if n := k.link.count(wire.KindBoxStart); n != 0 {
		t.Fatalf("%d box.start for a reach into a Box its host runs, want none", n)
	}
}

// A host that finds the held Box asleep under an ssh, as a sleep just after the wake leaves it, names it by its own
// name and says that Start wakes it.
func TestAnSSHTheHostFindsAsleepNamesTheHeldBoxAndItsStart(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	l := k.linkedSSH()
	l.refuse = &wire.Error{Code: wire.CodeRefused, Msg: wire.BoxAsleep(string(domain.MainBox))}
	_, err := k.h.c.BoxSSH(ctx, b.Key, domain.MainBox, heldKey)
	var we *wire.Error
	if want := "Box api is asleep; moor box start api wakes it."; !errors.As(err, &we) || we.Code != wire.CodeRefused || we.Msg != want {
		t.Fatalf("ssh into the Box asleep: %v, want the refusal %q", err, want)
	}
}

func TestABoxItsOwnerPutToSleepRefusesAReachUntilStartWakesIt(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	if err := k.h.c.SleepHeldBox(ctx, "kai", "api"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		err := k.h.c.WakeBox(ctx, b.Key)
		var refused domain.BoxRefusal
		if want := "Box api was put to sleep; moor box start api wakes it."; !errors.As(err, &refused) || string(refused) != want {
			t.Fatalf("a reach into the Box its owner put to sleep: %v, want %q", err, want)
		}
	}
	if n := k.link.count(wire.KindBoxStart); n != 0 || k.heldState(b.Key) != domain.HeldBoxAsleep || k.link.boxState(string(b.Key)) != "paused" {
		t.Fatalf("after the refused reaches: %d box.start, row %s, Box %s, want none and asleep", n, k.heldState(b.Key), k.link.boxState(string(b.Key)))
	}
	if err := k.h.c.StartHeldBox(ctx, "kai", "api"); err != nil {
		t.Fatal(err)
	}
	if row, _ := k.boxRow(b.Key); row.State != domain.HeldBoxRunning || !row.ReachWakes() {
		t.Fatalf("after Start the row is %s with %q, want running, the sleep forgotten", row.State, row.Reason)
	}
}

func TestAWakeWithNoFreeSlotNamesTheHostAndWhatHoldsIt(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	if err := k.h.c.SleepHeldBox(ctx, "kai", "api"); err != nil {
		t.Fatal(err)
	}
	st := k.h.c.cfg.Store.(roomed)
	st.m.Room = &domain.Room{Slots: 2, Taken: 2, Holders: []domain.TaskID{"7", "8"}, Proto: wire.ProtoHeldBox}
	k.h.c.cfg.Store = st
	err := k.h.c.StartHeldBox(ctx, "kai", "api")
	var refused domain.BoxRefusal
	want := "No free slot to wake Box api. engine-03's 2 slots are held by 2 running tasks."
	if !errors.As(err, &refused) || string(refused) != want {
		t.Fatalf("a wake on a full host: %v, want %q", err, want)
	}
	if n := k.link.count(wire.KindBoxStart); n != 0 || k.heldState(b.Key) != domain.HeldBoxAsleep {
		t.Fatalf("the refused wake sent %d box.start with the row %s, want none and asleep", n, k.heldState(b.Key))
	}
}

func TestAWakeThatRacesASleepEndsInOneState(t *testing.T) {
	ctx := context.Background()
	for range 20 {
		k, b := heldSleepRig(t, time.Hour)
		var wg sync.WaitGroup
		wg.Go(func() { _ = k.h.c.SleepHeldBox(ctx, "kai", "api") })
		wg.Go(func() { _ = k.h.c.StartHeldBox(ctx, "kai", "api") })
		wg.Go(func() { _ = k.h.c.WakeBox(ctx, b.Key) })
		wg.Wait()
		k.pass()
		row, box := k.heldState(b.Key), k.link.boxState(string(b.Key))
		agree := row == domain.HeldBoxRunning && box == "running" || row == domain.HeldBoxAsleep && box == "paused"
		if !agree {
			t.Fatalf("after the race the row is %s over a Box %s, want them to agree", row, box)
		}
	}
}

func TestAWakeTheHostRefusesLeavesTheBoxAsleepWithTheReasonAndTheNextWakeClearsIt(t *testing.T) {
	ctx := context.Background()
	k, b := heldSleepRig(t, time.Hour)
	if err := k.h.c.SleepHeldBox(ctx, "kai", "api"); err != nil {
		t.Fatal(err)
	}
	k.link.mu.Lock()
	k.link.boxErr = &wire.Error{Code: wire.CodeRefused, Msg: "the disk is full"}
	k.link.mu.Unlock()
	err := k.h.c.StartHeldBox(ctx, "kai", "api")
	var refused domain.BoxRefusal
	if want := "Box api could not wake: the disk is full"; !errors.As(err, &refused) || string(refused) != want {
		t.Fatalf("a wake the host refuses: %v, want %q", err, want)
	}
	if row, _ := k.boxRow(b.Key); row.State != domain.HeldBoxAsleep || row.Reason != "the disk is full" {
		t.Fatalf("after the refused wake the row is %s with %q, want asleep with the reason", row.State, row.Reason)
	}
	k.queueHolding("q1", 1)
	k.place()
	if !k.link.started("q1") {
		t.Fatal("q1 is still queued while the refused Box api is asleep")
	}
	k.link.mu.Lock()
	k.link.boxErr = nil
	k.link.mu.Unlock()
	if err := k.h.c.StartHeldBox(ctx, "kai", "api"); err != nil {
		t.Fatalf("the next wake: %v", err)
	}
	if row, _ := k.boxRow(b.Key); row.State != domain.HeldBoxRunning || row.Reason != "" || k.link.boxState(string(b.Key)) != "running" {
		t.Fatalf("after the next wake the row is %s with %q over a Box %s, want running with no reason", row.State, row.Reason, k.link.boxState(string(b.Key)))
	}
}

// twice has kai act on Box api by its name, then by its id.
func (k *keepRig) twice(act func(context.Context, domain.Person, string) error) {
	k.t.Helper()
	for _, ref := range []string{"api", "1"} {
		if err := act(context.Background(), "kai", ref); err != nil {
			k.t.Fatalf("kai acts on %s: %v", ref, err)
		}
	}
}

// ttyLink answers the Box's terminal read as a host whose newest terminal input is at, or whose Box has no terminal
// when at is zero, and keeps the commands it was asked to run.
type ttyLink struct {
	Link
	mu   sync.Mutex
	at   time.Time
	runs []string
}

func (l *ttyLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindBoxExec && op != wire.KindBoxExecWait {
		return l.Link.Open(ctx, op, body, out) //nolint:wrapcheck // a test double
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch o := out.(type) {
	case *wire.BoxExecStarted:
		l.runs = append(l.runs, body.(wire.BoxExec).Command)
		*o = wire.BoxExecStarted{N: len(l.runs)}
	case *wire.BoxExecResult:
		*o = wire.BoxExecResult{Ended: true}
		if !l.at.IsZero() {
			o.Head = strconv.FormatInt(l.at.Unix(), 10) + "\n"
		}
	}
	return nopStream{}, nil
}

func (l *ttyLink) asked() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.runs)
}

func ttyRig(t *testing.T, after time.Duration) (*keepRig, domain.Box, *ttyLink) {
	t.Helper()
	k, b := heldSleepRig(t, after)
	l := &ttyLink{Link: k.h.link}
	k.h.link = l
	return k, b, l
}

func TestAHeldBoxWhoseTerminalsWereLastTypedInLongAgoSleeps(t *testing.T) {
	k, b, l := ttyRig(t, 10*time.Minute)
	l.at = k.clock.Now().Add(-time.Hour)
	k.clock.Advance(11 * time.Minute)
	k.pass()
	if n := k.link.count(wire.KindBoxSleep); n != 1 || k.heldState(b.Key) != domain.HeldBoxAsleep {
		t.Fatalf("typed in an hour ago, idle 11 minutes: %d box.sleep, row %s, want it asleep", n, k.heldState(b.Key))
	}
	if got := l.asked(); len(got) != 1 || got[0] != ttyRead {
		t.Fatalf("the host was asked to run %q, want the terminal read once", got)
	}
}

func TestAHeldBoxWithNoTerminalSleeps(t *testing.T) {
	k, b, _ := ttyRig(t, 10*time.Minute)
	k.clock.Advance(11 * time.Minute)
	k.pass()
	if k.heldState(b.Key) != domain.HeldBoxAsleep {
		t.Fatalf("a Box with no terminal idle 11 minutes is %s, want it asleep", k.heldState(b.Key))
	}
}

func TestTypingInAHeldBoxsTerminalKeepsItAwakeAndMovesItsUse(t *testing.T) {
	k, b, l := ttyRig(t, 10*time.Minute)
	k.clock.Advance(11 * time.Minute)
	typed := k.clock.Now().Add(-2 * time.Minute).Truncate(time.Second)
	l.at = typed
	k.pass()
	got, err := k.boxRow(b.Key)
	if err != nil || got.State != domain.HeldBoxRunning || k.link.count(wire.KindBoxSleep) != 0 {
		t.Fatalf("typed in 2 minutes ago: row %+v, %v, %d box.sleep, want it running", got, err, k.link.count(wire.KindBoxSleep))
	}
	if !got.UsedAt.Equal(typed) {
		t.Fatalf("its use reads %v, want the typing at %v", got.UsedAt, typed)
	}
	k.clock.Advance(7 * time.Minute)
	k.pass()
	if k.heldState(b.Key) != domain.HeldBoxRunning || len(l.asked()) != 1 {
		t.Fatalf("8 minutes after the typing: row %s, %d reads, want it running with no second read", k.heldState(b.Key), len(l.asked()))
	}
	k.clock.Advance(3 * time.Minute)
	k.pass()
	if k.heldState(b.Key) != domain.HeldBoxAsleep {
		t.Fatalf("11 minutes after the typing, none since: row %s, want it asleep", k.heldState(b.Key))
	}
}

func TestATerminalTimeAheadOfTheClockCountsAsUseNow(t *testing.T) {
	k, b, l := ttyRig(t, 10*time.Minute)
	k.clock.Advance(11 * time.Minute)
	l.at = k.clock.Now().Add(time.Hour)
	k.pass()
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxRunning || !got.UsedAt.Equal(k.clock.Now()) {
		t.Fatalf("a terminal time an hour ahead: row %s used %v, want it running, used now %v", got.State, got.UsedAt, k.clock.Now())
	}
}
