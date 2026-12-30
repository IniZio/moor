package machine

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// wakeAtOnce lets every task that waits for the tasks it started wake, once a slot of its own is free.
func (k *keepRig) wakeAtOnce() {
	k.h.c.cfg.StartsEnded = func(context.Context, domain.TaskID) (string, bool, error) {
		return domain.StartsEndedPrefix + " Docs #t2 done, no result published.", true, nil
	}
}

// waiting runs a task that holds n slots and has it wait for the tasks it started.
func (k *keepRig) waiting(id domain.TaskID, n int) {
	k.t.Helper()
	k.runHolding(id, n)
	if _, err := k.svc.WaitForStarted(context.Background(), id); err != nil {
		k.t.Fatal(err)
	}
}

// shapedStore is a Store whose machine row shape changes.
type shapedStore struct {
	Store
	shape func(*domain.Machine)
}

func (s shapedStore) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	m, err := s.Store.Machine(ctx, id)
	s.shape(&m)
	return m, err //nolint:wrapcheck // a test double
}

func TestAQueuedTaskThatFitsDoesNotStartWhileAWakingTaskDoesNotFitAndNoQueueIsRead(t *testing.T) {
	k, reads := passRig(t, 2, "")
	k.wakeAtOnce()
	k.waiting("a1", 2)
	k.taskOn("b1")
	k.queueHolding("q1", 1)
	k.place()
	if n := reads.Load(); n != 0 || k.link.started("q1") {
		t.Fatalf("with a wake ahead that does not fit the pass read the queue %d times, or started q1", n)
	}
	if got := k.load("a1"); !got.WaitsForStarted() {
		t.Fatalf("a1, which holds two of two slots, is %s while b1 holds one, want still waiting", got.State)
	}
}

func TestADrainingMachineWithAFreeSlotReadsNoQueueAndStartsNothing(t *testing.T) {
	k := holdRig(t, 2)
	reads := &atomic.Int32{}
	k.h.c.cfg.Store = passStore{Store: drainingStore{k.h.c.cfg.Store.(slotStore)}, reads: reads}
	k.taskOn("a1")
	k.queueHolding("q1", 1)
	k.place()
	if n := reads.Load(); n != 0 || k.link.started("q1") {
		t.Fatalf("a draining machine with a free slot read the queue %d times, or started q1", n)
	}
}

// aheadStore is a Store that cannot read the run ahead of the task unread.
type aheadStore struct {
	Store
	unread domain.TaskID
}

func (s aheadStore) RunAhead(ctx context.Context, t domain.Task) (domain.Task, bool, error) {
	if t.ID == s.unread {
		return domain.Task{}, false, errors.New("not read")
	}
	return s.Store.RunAhead(ctx, t) //nolint:wrapcheck // a test double
}

func TestATaskWhoseRunAheadCannotBeReadStaysQueuedWithNoNoteAndTheNextOneStarts(t *testing.T) {
	k := newKeepRig(t).wide(1)
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.Store = aheadStore{Store: k.h.c.cfg.Store, unread: "q1"}
	k.startMap("q1", "71")
	k.startMap("q2", "")
	k.place()
	if got := k.load("q1"); got.State != domain.Queued || k.lastNote("q1") != "" {
		t.Fatalf("q1, whose run ahead was not read, is %s with the note %q, want queued with none", got.State, k.lastNote("q1"))
	}
	if got := k.load("q2"); got.State != domain.Running {
		t.Fatalf("q2 is %s after q1, which the pass held back, want running", got.State)
	}
}

func TestTheRoomHoldsTheWakesThatFitAndTheOneThatDoesNot(t *testing.T) {
	for _, c := range []struct {
		name  string
		slots int
		wakes int // the slots the waiting task holds
		shape func(*domain.Machine)
		want  domain.Room
	}{
		{"a wake that fits", 3, 1, func(*domain.Machine) {}, domain.Room{Slots: 3, Free: 1, Taken: 2, Holders: []domain.TaskID{"a1", "w1"}}},
		{
			"a wake that does not fit on a draining machine", 2, 2, func(m *domain.Machine) { m.DrainingSince = time.Unix(1, 0) },
			domain.Room{Slots: 2, Free: 1, Taken: 1, Holders: []domain.TaskID{"a1"}, Wake: &domain.QueuedTask{ID: "w1", Slots: 2}, Draining: true},
		},
		{
			"a machine that updates", 2, 2, func(m *domain.Machine) { m.Update.State = domain.UpdateUpdating },
			domain.Room{Slots: 2, Taken: 1, Holders: []domain.TaskID{"a1"}, Updating: true},
		},
	} {
		k := holdRig(t, c.slots)
		k.h.proto = wire.ProtoLazyBox
		k.h.c.cfg.Lock = func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) { return &l, nil }
		k.h.c.cfg.Store = shapedStore{Store: k.h.c.cfg.Store, shape: c.shape}
		k.wakeAtOnce()
		k.taskOn("a1")
		k.waiting("w1", c.wakes)
		m, err := k.h.c.cfg.Store.Machine(context.Background(), "r1")
		if err != nil {
			t.Fatal(err)
		}
		_, got, err := k.h.wakeable(context.Background(), m)
		c.want.Proto, c.want.Typed = wire.ProtoLazyBox, true
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: room %+v, err %v, want %+v", c.name, got, err, c.want)
		}
	}
}
