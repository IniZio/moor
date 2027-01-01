package main

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// task is the stored task of the rig.
func (w *wakeRig) task() domain.Task {
	w.t.Helper()
	got, err := w.p.db.Load(context.Background(), w.id)
	if err != nil {
		w.t.Fatal(err)
	}
	return got
}

// sweep is the time-limit sweep a machine runs on every tick, on a task it is due for.
func (w *wakeRig) sweep() {
	w.t.Helper()
	if !w.task().Due(w.clock.Now()) {
		return
	}
	if _, err := w.p.tasks.TimeLimit(context.Background(), w.id); err != nil {
		w.t.Fatal(err)
	}
}

// is checks where the task stands after step: its state, what it waits for, and whether its Boxes stop and its slot is
// free, as the machine reads them.
func (w *wakeRig) is(step string, state domain.State, awaits domain.Awaits, parked bool) {
	w.t.Helper()
	got := w.task()
	if got.State != state || got.Awaits != awaits || got.BoxesSleep() != parked || got.Run != 1 || got.WaitsForPerson() {
		w.t.Fatalf("after %s: %s awaits %q, Boxes stop %v, run %d, asks %v; want %s awaits %q, Boxes stop %v, run 1, no question",
			step, got.State, got.Awaits, got.BoxesSleep(), got.Run, got.WaitsForPerson(), state, awaits, parked)
	}
}

// The live fault of 27 Dec, in a Slack thread: the agent publishes mid-turn and the task runs on with its Box; a turn's
// end idles it, its status line unchanged; a line within ten minutes is typed into the same session; ten idle minutes
// stop its Box and free its slot; a line then has it wait for its slot, held until the slot is back, and runs it again; a
// day with no message ends it, kept, and a line then reopens it.
func TestAThreadsTaskIdlesAfterItsTurnAndEveryLineWakesItUntilADayPasses(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, cardRig(t))
	status := w.bots()[0]
	seq := w.lastSeq()
	w.publish()
	w.is("a publish mid-turn", domain.Running, "", false)
	w.turnEnds(1)
	w.is("the turn's end", domain.Waiting, domain.AwaitsIdle, false)
	w.p.ends.wait()
	if got, _ := w.fake.Message(shopChan, status.TS); got.Text != status.Text || w.updates() != 0 {
		t.Errorf("status %q after %d edits, want the start's line %q unedited", got.Text, w.updates(), status.Text)
	}
	w.say(0, "also the footer")
	w.is("a line within ten minutes", domain.Running, "", false)
	w.turnEnds(2)
	w.clock.Advance(domain.ParkAfter)
	w.sweep()
	w.is("ten idle minutes", domain.Waiting, domain.AwaitsIdleParked, true)
	if !w.task().HoldsNoSlot() {
		t.Fatal("the parked task still holds its slot")
	}
	w.say(0, "and the header")
	w.is("a line to the parked task", domain.Waiting, domain.AwaitsWoken, true)
	if got := w.session.lines(); slices.Contains(got, "and the header") {
		t.Errorf("typed %q while the task waits for its slot, want the line held", got)
	}
	w.report(task.Report{Kind: task.SlotBack, Run: 1, Runner: "r1"})
	w.is("its slot given back", domain.Running, "", false)
	w.turnEnds(3)
	w.clock.Advance(domain.IdleEnd)
	w.sweep()
	w.is("a day with no message", domain.Done, "", true)
	w.p.ends.wait()
	if got, _ := w.fake.Message(shopChan, status.TS); got.Text != statusLine("Quiet", w.id) {
		t.Errorf("status %q, want it quiet, not done", got.Text)
	}
	w.say(0, "one more thing")
	w.turnStarts()
	want := []string{
		"running to running: published version 1",
		"running to waiting: " + domain.ReasonIdle,
		"waiting to running: " + domain.ReasonWoken,
		"running to waiting: " + domain.ReasonIdle,
		"waiting to running: " + domain.ReasonWokenSlotBack,
		"running to waiting: " + domain.ReasonIdle,
		"waiting to done: " + domain.ReasonIdleEnded,
		"done to running: someone else typed",
	}
	if got := w.moves(seq); !slices.Equal(got, want) {
		t.Errorf("moves\n%q\nwant\n%q", got, want)
	}
	if got, want := w.session.lines(), []string{"also the footer", "one more thing"}; !slices.Equal(got, want) {
		t.Errorf("typed %q, want %q", got, want)
	}
}

// A line in the thread that begins no turn, such as a slash command, runs the idle task only until TurnBeginsWithin passes
// with no working line: then it is idle again, and ten minutes later its Box stops and its slot is free. The line takes
// the road a line typed on the task's page takes.
func TestAThreadLineThatBeginsNoTurnLeavesItsTaskIdleAndFreesItsSlotLater(t *testing.T) {
	t.Parallel()
	w := newWakeRig(t)
	seq := w.lastSeq()
	w.publish()
	w.turnEnds(1)
	w.say(0, "/compact")
	w.is("a line to the idle task", domain.Running, "", false)
	w.clock.Advance(domain.TurnBeginsWithin)
	w.sweep()
	w.is("no turn within the time", domain.Waiting, domain.AwaitsIdle, false)
	w.clock.Advance(domain.ParkAfter)
	w.sweep()
	w.is("ten minutes on", domain.Waiting, domain.AwaitsIdleParked, true)
	if got := w.moves(seq); !slices.Contains(got, "running to waiting: "+domain.ReasonNoTurn) {
		t.Errorf("moves %q, want one for %q", got, domain.ReasonNoTurn)
	}
}

// A person's End ends an idle thread task, kept as any done task is.
func TestAPersonsEndEndsAnIdleThreadTask(t *testing.T) {
	t.Parallel()
	w := newWakeRig(t)
	w.publish()
	w.turnEnds(1)
	if _, err := w.p.tasks.End(context.Background(), w.id); err != nil {
		t.Fatal(err)
	}
	if got := w.task(); got.State != domain.Done || got.KeepUntil.IsZero() {
		t.Errorf("ended idle task is %s kept until %v, want done and kept", got.State, got.KeepUntil)
	}
}
