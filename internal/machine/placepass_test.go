package machine

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// passStore counts the reads of the queue and fails to read one task.
type passStore struct {
	Store
	reads   *atomic.Int32
	unknown domain.TaskID
}

func (s passStore) WaitingTasks(ctx context.Context, limit int) ([]domain.TaskID, error) {
	s.reads.Add(1)
	return s.Store.WaitingTasks(ctx, limit) //nolint:wrapcheck // a test double
}

func (s passStore) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	if id == s.unknown {
		return domain.Task{}, errors.New("not read")
	}
	return s.Store.Load(ctx, id) //nolint:wrapcheck // a test double
}

// passRig is holdRig whose store counts the reads of the queue and cannot read the task unknown.
func passRig(t *testing.T, slots int, unknown domain.TaskID) (*keepRig, *atomic.Int32) {
	t.Helper()
	k := holdRig(t, slots)
	reads := &atomic.Int32{}
	k.h.c.cfg.Store = passStore{Store: k.h.c.cfg.Store, reads: reads, unknown: unknown}
	return k, reads
}

func TestAFullMachineReadsNoQueue(t *testing.T) {
	k, reads := passRig(t, 1, "")
	k.taskOn("a1")
	k.queueHolding("q1", 1)
	k.place()
	if n := reads.Load(); n != 0 || k.link.started("q1") {
		t.Fatalf("a machine with no free slot read the queue %d times, or started q1", n)
	}
}

func TestATaskThatCannotBeReadIsOfferedAndHoldsOneSlot(t *testing.T) {
	k, _ := passRig(t, 1, "q1")
	k.queueHolding("q1", 1)
	k.queueHolding("q2", 1)
	k.place()
	if k.link.started("q2") {
		t.Fatal("q2 started on the one slot ahead of q1, which could not be read")
	}

	k, _ = passRig(t, 2, "q1")
	k.queueHolding("q1", 2)
	k.queueHolding("q2", 1)
	k.place()
	if !k.link.started("q2") {
		t.Fatal("q2 did not start beside q1, which could not be read and holds one of two slots")
	}
}

func TestATaskTheMachinePassesIsNotedOnceInAPassThatReadsTheQueueTwice(t *testing.T) {
	k, reads := passRig(t, 1, "")
	k.queueHolding("q1", 2)
	k.queueHolding("q2", 1)
	k.place()
	if n := reads.Load(); n != 2 {
		t.Fatalf("the pass read the queue %d times, want twice", n)
	}
	if n := k.notes("q1", domain.PhaseQueuedForMachine); n != 1 {
		t.Fatalf("q1 has %d notes of %q after one pass, want one: %+v", n, domain.PhaseQueuedForMachine, k.mem.Events("q1"))
	}
	if !k.link.started("q2") {
		t.Fatal("q2 did not start after the task the machine passed")
	}
}

func TestTheHostIsAskedOnlyWhenATaskWouldStart(t *testing.T) {
	k, _ := passRig(t, 1, "")
	k.queueHolding("q1", 2)
	k.place()
	if n := k.link.count(wire.KindRunnerReport); n != 0 {
		t.Fatalf("the host was asked %d times while no task would start, want none", n)
	}
	k.queueHolding("q2", 1)
	k.place()
	if n := k.link.count(wire.KindRunnerReport); n != 1 || !k.link.started("q2") {
		t.Fatalf("the host was asked %d times for q2, want once, and q2 started: %v", n, k.link.started("q2"))
	}
}
