package machine

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// heldLoads counts the task reads of held Box keys, which reconcile never makes.
type heldLoads struct {
	Store
	n *atomic.Int32
}

func (s heldLoads) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	if domain.IsHeldBox(id) {
		s.n.Add(1)
	}
	return s.Store.Load(ctx, id) //nolint:wrapcheck // a test double
}

// holdBox makes kai's Box of name on r1 in state, with task working in it when not empty.
func (k *keepRig) holdBox(name domain.BoxName, state domain.HeldBoxState, task domain.TaskID) domain.Box {
	k.t.Helper()
	ctx := context.Background()
	k.h.c.cfg.Boxes = k.mem
	at := k.clock.Now()
	b, err := k.mem.MakeBox(ctx, domain.Box{Owner: "kai", Name: name, State: domain.HeldBoxCreating, CreatedAt: at, ChangedAt: at})
	if err != nil {
		k.t.Fatal(err)
	}
	if err := k.mem.SetBoxState(ctx, b.Key, "r1", state, at); err != nil {
		k.t.Fatal(err)
	}
	if task != "" {
		if err := k.mem.ClaimBox(ctx, b.Key, task, at); err != nil {
			k.t.Fatal(err)
		}
		b.Holds++
	}
	b.Host, b.State, b.Task = "r1", state, task
	return b
}

func TestReconcileKeepsAHeldBoxWithARowAndStopsOneWithoutWithNoTaskRead(t *testing.T) {
	k := newKeepRig(t)
	loads := &atomic.Int32{}
	k.h.c.cfg.Store = heldLoads{Store: k.h.c.cfg.Store, n: loads}
	b := k.holdBox("api", domain.HeldBoxRunning, "12")
	k.link.held = append(k.link.held, string(b.Key))
	k.reconcile()
	if n := k.link.count(wire.KindTaskStop); n != 0 {
		t.Fatalf("a held Box with a row got %d task.stop, want none", n)
	}
	k.clock.Advance(3 * limit)
	k.reconcile()
	if n, rels := k.link.count(wire.KindTaskStop), len(k.link.rels); n != 0 || rels != 0 {
		t.Fatalf("past every keep window a held Box got %d task.stop and %d releases, want none", n, rels)
	}
	k.link.held = append(k.link.held, string(domain.HeldBoxKey(99)))
	k.reconcile()
	if n := k.link.count(wire.KindTaskStop); n != 1 {
		t.Fatalf("a held Box key with no row got %d task.stop, want one", n)
	}
	if n := loads.Load(); n != 0 {
		t.Errorf("reconcile read %d tasks of held Box keys, want none", n)
	}
}

func TestARunningHeldBoxWithNoTaskTakesOneSlotOfItsHost(t *testing.T) {
	holder := func(b domain.Box) []domain.BoxHolder {
		return []domain.BoxHolder{{Key: b.Key, Name: b.Name, Owner: b.Owner}}
	}
	for _, c := range []struct {
		name  string
		state domain.HeldBoxState
		task  domain.TaskID
		want  func(b domain.Box) domain.Room
	}{
		{"running with no task", domain.HeldBoxRunning, "", func(b domain.Box) domain.Room {
			return domain.Room{Slots: 3, Free: 1, Taken: 2, Holders: []domain.TaskID{"a1"}, Boxes: holder(b)}
		}},
		{"asleep", domain.HeldBoxAsleep, "", func(domain.Box) domain.Room {
			return domain.Room{Slots: 3, Free: 2, Taken: 1, Holders: []domain.TaskID{"a1"}}
		}},
		{"stopped", domain.HeldBoxStopped, "", func(domain.Box) domain.Room {
			return domain.Room{Slots: 3, Free: 2, Taken: 1, Holders: []domain.TaskID{"a1"}}
		}},
		{"running with the task a1 working in it", domain.HeldBoxRunning, "a1", func(domain.Box) domain.Room {
			return domain.Room{Slots: 3, Free: 2, Taken: 1, Holders: []domain.TaskID{"a1"}}
		}},
	} {
		k := holdRig(t, 3)
		k.taskOn("a1")
		b := k.holdBox("api", c.state, c.task)
		m, err := k.h.c.cfg.Store.Machine(context.Background(), "r1")
		if err != nil {
			t.Fatal(err)
		}
		_, got, err := k.h.wakeable(context.Background(), m)
		got.Proto, got.Typed = 0, false
		if want := c.want(b); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: room %+v, err %v, want %+v", c.name, got, err, want)
		}
	}
}

func TestAQueuedTaskWaitsWhileAHeldBoxTakesTheLastSlot(t *testing.T) {
	k := holdRig(t, 2)
	k.taskOn("a1")
	k.holdBox("api", domain.HeldBoxRunning, "")
	k.queueHolding("q1", 1)
	k.place()
	if got := k.load("q1"); got.State != domain.Queued || k.link.started("q1") {
		t.Fatalf("q1 is %s while a1 and Box api of kai hold both slots, want queued", got.State)
	}
}

func TestTheRefusalOfABoxForWantOfASlotNamesTheHeldBoxes(t *testing.T) {
	k := twoSlotRig(t)
	k.holdBox("dev", domain.HeldBoxRunning, "")
	out := k.ensureNamed("api", false)
	want := "this host has no free slot for Box api: its 3 slots are held by 2 running tasks and Box dev of kai. A saved task that needs more than one Box at once declares it with the boxes key, as in \"boxes: 2\""
	if out.Result != BoxStartFailed || out.Reason != want {
		t.Fatalf("t1's second Box got %+v, want refused: %q", out, want)
	}
}
