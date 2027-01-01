package machine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func sleepRig(t *testing.T) *keepRig {
	t.Helper()
	k := parkedRig(t)
	k.h.proto = wire.ProtoBoxSleep
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxReady}); err != nil {
		t.Fatal(err)
	}
	return k
}

func (k *keepRig) wantAsleep(id domain.TaskID) {
	k.t.Helper()
	if n, stops := k.link.count(wire.KindBoxSleep), k.link.count(wire.KindBoxStop); n != 1 || stops != 0 {
		k.t.Fatalf("box.sleep sent %d times and box.stop %d, want one sleep and no stop", n, stops)
	}
	if got := k.boxStates(id); len(got) == 0 || got[len(got)-1] != "asleep:24 MiB in memory, 333 MiB in swap" {
		k.t.Fatalf("Box rows %q, want the last asleep with what it holds", got)
	}
	if got := k.noteDetails(id, domain.PhaseBoxAsleep); len(got) != 1 || !strings.HasPrefix(got[0], "24 MiB in memory, 333 MiB in swap") {
		k.t.Fatalf("asleep notes %q, want one that says what the Box holds", got)
	}
}

func (k *keepRig) answer(id domain.TaskID) {
	k.t.Helper()
	if _, err := k.svc.Answered(context.Background(), id, "ann", 0); err != nil {
		k.t.Fatal(err)
	}
}

func (k *keepRig) sentTexts() []string {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	var out []string
	for _, s := range k.link.sends {
		out = append(out, s.Text)
	}
	return out
}

func TestParkedTaskBoxSleeps(t *testing.T) {
	k := sleepRig(t)
	k.reconcile()
	k.wantAsleep("t1")
	k.reconcile()
	if n := k.link.count(wire.KindBoxSleep); n != 1 {
		t.Fatalf("box.sleep sent %d times over two ticks, want once", n)
	}
	if k.link.count(wire.KindTaskStop) != 0 || len(k.link.rels) != 0 {
		t.Fatal("the sleep removed the task's containers")
	}
}

func TestDoneTaskBoxSleeps(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	k.end("t1")
	k.reconcile()
	k.wantAsleep("t1")
	if got := k.load("t1").State; got != domain.Done {
		t.Fatalf("the task is %s after its Box slept", got)
	}
}

func TestOldRunnerStopsBox(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep-1)
	k.end("t1")
	k.reconcile()
	if n, stops := k.link.count(wire.KindBoxSleep), k.link.count(wire.KindBoxStop); n != 0 || stops != 1 {
		t.Fatalf("a runner below box.sleep got %d sleeps and %d stops, want one stop", n, stops)
	}
	if got := k.boxStates("t1"); len(got) != 1 || got[0] != "stopped:" {
		t.Fatalf("Box rows %q, want one stopped", got)
	}
}

func TestSlotBackWakesBeforeLine(t *testing.T) {
	k := sleepRig(t)
	k.reconcile()
	k.answer("t1")
	k.placeOnce()
	k.link.mu.Lock()
	start, send := slices.Index(k.link.ops, wire.KindBoxStart), slices.Index(k.link.ops, wire.KindTermSend)
	k.link.mu.Unlock()
	if start < 0 || send < 0 || start > send {
		t.Fatalf("box.start at %d and the line at %d of the ops, want the wake first", start, send)
	}
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" || k.link.boxState("t1") != "running" {
		t.Fatalf("Box rows %q with the Box %s, want it awake and ready", got, k.link.boxState("t1"))
	}
	if got := k.sentTexts(); !slices.Equal(got, []string{"moor: this task has its host slot again."}) {
		t.Fatalf("typed %q, want only that the slot is back", got)
	}
}

func TestASlotBackAfterAStopSaysTheBoxesAreStopped(t *testing.T) {
	k := parkedRig(t)
	k.h.proto = wire.ProtoBoxSleep - 1
	k.reconcile()
	k.answer("t1")
	k.placeOnce()
	want := "moor: this task has its host slot again. Its Boxes are stopped with their files kept: box_start one before a command in it."
	if got := k.sentTexts(); !slices.Equal(got, []string{want}) || k.link.count(wire.KindBoxStart) != 0 {
		t.Fatalf("typed %q after %d starts, want today's line and no start", got, k.link.count(wire.KindBoxStart))
	}
}

func TestABoxThatCouldNotPauseStops(t *testing.T) {
	k := sleepRig(t)
	k.link.sleepErr = &wire.Error{Code: wire.CodeInternal, Msg: "docker: pause: cgroup frozen"}
	k.reconcile()
	k.reconcile()
	if n, stops := k.link.count(wire.KindBoxSleep), k.link.count(wire.KindBoxStop); n != 1 || stops != 1 {
		t.Fatalf("%d sleeps and %d stops over two ticks, want one of each", n, stops)
	}
	if got := k.noteDetails("t1", domain.PhaseBoxStopped); len(got) != 1 || got[0] != "it could not sleep: docker: pause: cgroup frozen" {
		t.Fatalf("stopped notes %q, want the one that says why it did not sleep", got)
	}
	if got := k.boxStates("t1"); got[len(got)-1] != "stopped:" {
		t.Fatalf("Box rows %q, want it stopped", got)
	}
}

func TestABoxWhoseMemoryStayedInPlaceStaysAsleep(t *testing.T) {
	k := sleepRig(t)
	k.link.sleepErr = &wire.Error{Code: wire.CodeInternal, Msg: "docker: the Box is paused, but its memory was not pushed out: exit 1"}
	k.link.sleepPaused = true
	k.reconcile()
	k.reconcile()
	if n, stops := k.link.count(wire.KindBoxSleep), k.link.count(wire.KindBoxStop); n != 1 || stops != 0 {
		t.Fatalf("%d sleeps and %d stops over two ticks, want one sleep and no stop", n, stops)
	}
	if got := k.noteDetails("t1", domain.PhaseBoxAsleep); len(got) != 1 || !strings.Contains(got[0], "its memory was not pushed out") {
		t.Fatalf("asleep notes %q, want one with the runner's line", got)
	}
	if got := k.boxStates("t1"); !strings.HasPrefix(got[len(got)-1], "asleep:") {
		t.Fatalf("Box rows %q, want it asleep", got)
	}
}

func TestAWakeThatFailsFailsTheBox(t *testing.T) {
	k := sleepRig(t)
	k.reconcile()
	k.link.boxErr = &wire.Error{Code: wire.CodeInternal, Msg: "docker: unpause: no such container"}
	k.answer("t1")
	k.placeOnce()
	if got := k.boxStates("t1"); got[len(got)-1] != "failed:docker: unpause: no such container" {
		t.Fatalf("Box rows %q, want it failed with the runner's line", got)
	}
	k.tickOnce()
	if n := k.link.count(wire.KindBoxStart); n != 1 {
		t.Fatalf("box.start sent %d times, want the one wake and no other", n)
	}
	if got := k.sentTexts(); len(got) != 1 || !strings.Contains(got[0], "Its Boxes are stopped") {
		t.Fatalf("typed %q, want one line that the Boxes do not run", got)
	}
}

// A task that holds its slot again is woken by the tick, and the floor never stops its Box, however short the host is.
func TestTheFloorWakesATaskThatHoldsItsSlotAndStopsNone(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	k.fallAsleep("t1")
	k.link.swap = swapOf(0)
	k.reconcile()
	if stops, starts := k.link.count(wire.KindBoxStop), k.link.count(wire.KindBoxStart); stops != 0 || starts != 1 {
		t.Fatalf("%d stops and %d starts of a running task's sleeping Box, want one wake and no stop", stops, starts)
	}
	if k.link.boxState("t1") != "running" {
		t.Fatalf("the Box is %s, want it awake", k.link.boxState("t1"))
	}
}

func TestAMessageDuringTheSleepEndsWithTheBoxAwake(t *testing.T) {
	k := sleepRig(t)
	k.link.inSleep = func() {
		k.link.inSleep = nil
		k.answer("t1")
		if err := k.h.place(context.Background()); err != nil {
			t.Error(err)
		}
	}
	k.reconcile()
	if got := k.sentTexts(); len(got) != 0 {
		t.Fatalf("typed %q while the Box fell asleep, want the line held for its wake", got)
	}
	k.reconcile()
	k.tickOnce()
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" || k.link.boxState("t1") != "running" {
		t.Fatalf("Box rows %q with the Box %s, want it awake and ready", got, k.link.boxState("t1"))
	}
	if got := k.sentTexts(); !slices.Equal(got, []string{"moor: this task has its host slot again."}) {
		t.Fatalf("typed %q, want the slot-back line once", got)
	}
}

func TestATickDuringTheSleepSendsNoSecondSleep(t *testing.T) {
	k := sleepRig(t)
	release := make(chan struct{})
	k.link.inSleep = func() { <-release }
	for range 2 {
		if err := k.h.reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	k.h.wg.Wait()
	if n := k.link.count(wire.KindBoxSleep); n != 1 {
		t.Fatalf("box.sleep sent %d times, want once", n)
	}
}

func TestAnAsleepTaskIsReleasedAtTheEndOfItsWindow(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	k.end("t1")
	k.reconcile()
	k.clock.Advance(window)
	k.reconcile()
	if !slices.Equal(k.link.rels, []string{"t1"}) || k.link.count(wire.KindBoxStop) != 0 {
		t.Fatalf("released %v after %d stops, want t1 released with its Box asleep", k.link.rels, k.link.count(wire.KindBoxStop))
	}
}

func TestBoxStartWakesAnAsleepBoxWithNoRestart(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	defer k.h.c.hold(k.h)()
	k.link.parts["t1"][1].State = "paused"
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxAsleep}); err != nil {
		t.Fatal(err)
	}
	out, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "")
	if err != nil || out.Restarted || out.Result != BoxStartedNow {
		t.Fatalf("box_start of an asleep Box: %+v, %v, want it started now with no restart", out, err)
	}
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" {
		t.Fatalf("Box rows %q, want it ready", got)
	}
}

func TestATickWakesABoxTheRunnerListsPausedUnderAReadyRow(t *testing.T) {
	k := boxRig(t, wire.ProtoBoxSleep)
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxReady}); err != nil {
		t.Fatal(err)
	}
	k.link.parts["t1"][1].State = "paused"
	k.reconcile()
	if n := k.link.count(wire.KindBoxStart); n != 1 || k.link.boxState("t1") != "running" {
		t.Fatalf("%d box.start with the Box %s, want one wake of the paused Box", n, k.link.boxState("t1"))
	}
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" {
		t.Fatalf("Box rows %q, want it ready", got)
	}
}

func TestASleepWhoseReplyWasLostIsWokenBeforeTheSlotBackLine(t *testing.T) {
	k := sleepRig(t)
	k.link.sleepErr = &wire.Error{Code: wire.CodeCancelled, Msg: "the link closed"}
	k.link.sleepPaused = true
	k.reconcile()
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" || k.link.boxState("t1") != "paused" {
		t.Fatalf("Box rows %q with the Box %s, want a ready row over a paused Box", got, k.link.boxState("t1"))
	}
	k.answer("t1")
	k.reconcile()
	k.placeOnce()
	k.link.mu.Lock()
	start, send := slices.Index(k.link.ops, wire.KindBoxStart), slices.Index(k.link.ops, wire.KindTermSend)
	k.link.mu.Unlock()
	if start < 0 || send < 0 || start > send || k.link.boxState("t1") != "running" {
		t.Fatalf("box.start at %d and the line at %d of the ops with the Box %s, want the wake first", start, send, k.link.boxState("t1"))
	}
	if got := k.sentTexts(); !slices.Equal(got, []string{"moor: this task has its host slot again."}) {
		t.Fatalf("typed %q, want only that the slot is back", got)
	}
}

// sleep pauses the task's running Box and tells it holds 24 MiB in memory and 333 MiB in swap.
func (l *fakeLink) sleep(body, out any) (Stream, error) {
	if l.inSleep != nil {
		l.inSleep()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	task := body.(wire.BoxSleep).Task
	if l.sleepErr != nil && !l.sleepPaused {
		return nil, l.sleepErr
	}
	var slept []wire.BoxSlept
	for i, p := range l.parts[task] {
		if p.Name == "box" && p.State == "running" {
			l.parts[task][i].State = "paused"
			slept = append(slept, wire.BoxSlept{Memory: 24 << 20, Swap: 333 << 20})
		}
	}
	if l.sleepErr != nil {
		return nil, l.sleepErr
	}
	out.(*wire.BoxSleepReply).Boxes = slept
	return nopStream{}, nil
}

func (l *fakeLink) boxState(task string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range l.parts[task] {
		if p.Name == "box" {
			return p.State
		}
	}
	return ""
}

// A person's line held for a task that gave up its slot is the wake once the slot is back: it is typed alone, and no
// slot-back line is typed before it or owed after it.
func TestAPersonsLineHeldForATaskThatGaveUpItsSlotIsTheWakeOnceTheSlotIsBack(t *testing.T) {
	k := sleepRig(t)
	k.reconcile()
	said := domain.MessageData{Role: domain.RolePerson, By: "mei", Text: "and the header", Source: domain.SourceTyped, ID: "line-header", Held: domain.HeldScreen}
	if _, err := k.svc.Hear(context.Background(), "t1", said); err != nil {
		t.Fatal(err)
	}
	k.tickOnce()
	k.h.retypeWakeLines(context.Background())
	k.h.retypeWakeLines(context.Background())
	// The fake runner does not note a line it holds, so the second pass sends the same id again, which a runner drops.
	k.link.mu.Lock()
	for _, s := range k.link.sends {
		if s.Text != "and the header" || s.ID != "line-header" {
			t.Errorf("typed %+v, want only the person's line", s)
		}
	}
	k.link.mu.Unlock()
	rows, err := k.h.c.cfg.Store.EventsAfter(context.Background(), "t1", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	if _, owed := domain.SlotBackOwed(k.load("t1").Run, rows); owed {
		t.Fatal("a slot-back line is still owed after the person's line")
	}
}

// A person's line that is not an answer, to a task parked while it waits for a person with its Box asleep, asks for the
// slot and waits for the wake, as an answer does: the Box is started and ready before the line is typed, and the ask
// stays open.
func TestALineToAParkedTaskIsTypedOnlyOnceItsBoxIsAwake(t *testing.T) {
	k := sleepRig(t)
	k.reconcile()
	said := domain.MessageData{Role: domain.RolePerson, By: "mei", Text: "and the header", Source: domain.SourceTyped, ID: "line-header", Held: domain.HeldScreen}
	if _, err := k.svc.Hear(context.Background(), "t1", said); err != nil {
		t.Fatal(err)
	}
	if got := k.load("t1"); got.Awaits != domain.AwaitsSlotAsked || len(k.sentTexts()) != 0 {
		t.Fatalf("t1 awaits %q with %q typed, want its slot asked and the line held", got.Awaits, k.sentTexts())
	}
	k.tickOnce()
	k.h.retypeWakeLines(context.Background())
	k.link.mu.Lock()
	start, send := slices.Index(k.link.ops, wire.KindBoxStart), slices.Index(k.link.ops, wire.KindTermSend)
	k.link.mu.Unlock()
	if start < 0 || send < 0 || start > send {
		t.Fatalf("box.start at %d and the first line at %d of the ops, want the wake first", start, send)
	}
	if got := k.boxStates("t1"); got[len(got)-1] != "ready:" {
		t.Fatalf("Box rows %q, want it ready", got)
	}
	if got := k.sentTexts(); !slices.Equal(got, []string{"and the header"}) {
		t.Fatalf("typed %q, want the person's line once, alone", got)
	}
	if got := k.load("t1"); !got.WaitsForPerson() || got.HoldsNoSlot() {
		t.Fatalf("t1 = %s awaits %q, want it holding its slot with its ask open", got.State, got.Awaits)
	}
}
