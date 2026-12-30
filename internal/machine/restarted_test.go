package machine

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// rowReads counts the reads of a task's rows, which a tick must not make for each task it holds.
type rowReads struct {
	Store
	n *atomic.Int64
}

func (s rowReads) EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error) {
	s.n.Add(1)
	return s.Store.EventsAfter(ctx, id, after, limit) //nolint:wrapcheck // a test double
}

// asleepAndCounted is a parked task whose Box sleeps, on a store that counts the reads of rows.
func asleepAndCounted(t *testing.T) (*keepRig, *atomic.Int64) {
	t.Helper()
	k := sleepRig(t)
	reads := &atomic.Int64{}
	k.h.c.cfg.Store = rowReads{Store: k.h.c.cfg.Store, n: reads}
	k.reconcile()
	k.wantAsleep("t1")
	return k, reads
}

// A host reboot, or a Docker restart with no live-restore, leaves a sleeping Box's container exited. The Box row follows
// it once, with a note that says why, and the words that follow a stopped Box follow by themselves.
func TestASleepingBoxTheMachineRestartedOverIsStopped(t *testing.T) {
	k, reads := asleepAndCounted(t)
	k.link.parts["t1"][1].State = "exited"
	k.reconcile()
	if got := k.boxStates("t1"); got[len(got)-1] != "stopped:" {
		t.Fatalf("Box rows %q, want the last stopped as its host restarted", got)
	}
	if got := k.noteDetails("t1", domain.PhaseBoxStopped); !slices.Equal(got, []string{"its host restarted"}) {
		t.Fatalf("stopped notes %q, want the one that says its host restarted", got)
	}
	rows, n := len(k.mem.Events("t1")), reads.Load()
	for range 3 {
		k.reconcile()
	}
	if got := len(k.mem.Events("t1")); got != rows || reads.Load() != n {
		t.Fatalf("three more ticks wrote %d rows and read rows %d times, want none: a parked task with a stopped Box costs nothing", got-rows, reads.Load()-n)
	}
	k.answer("t1")
	k.placeOnce()
	if got := k.sentTexts(); len(got) != 1 || !strings.Contains(got[0], "Its Boxes are stopped") || k.link.count(wire.KindBoxStart) != 0 {
		t.Fatalf("typed %q after %d starts, want the slot-back line that says the Boxes are stopped and no wake", got, k.link.count(wire.KindBoxStart))
	}
}

func TestASleepingBoxStaysAsleepWhileTheRunnerListsItPaused(t *testing.T) {
	k, reads := asleepAndCounted(t)
	rows, n := len(k.mem.Events("t1")), reads.Load()
	for range 3 {
		k.reconcile()
	}
	if got := len(k.mem.Events("t1")); got != rows || reads.Load() != n {
		t.Fatalf("three ticks over a paused Box wrote %d rows and read rows %d times, want none", got-rows, reads.Load()-n)
	}
}

// A task whose Box fell asleep, restarted with the machine and fell asleep again is read again when its Box is found down.
func TestABoxThatSleptAgainAfterARestartIsStoppedByTheNextRestart(t *testing.T) {
	k, _ := asleepAndCounted(t)
	k.link.parts["t1"][1].State = "exited"
	k.reconcile()
	k.link.parts["t1"][1].State = "paused"
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.BoxMoved, Run: 1, Box: domain.BoxAsleep}); err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	k.link.parts["t1"][1].State = "exited"
	k.reconcile()
	if got := k.boxStates("t1"); got[len(got)-1] != "stopped:" {
		t.Fatalf("Box rows %q, want the second restart to stop it too", got)
	}
}
