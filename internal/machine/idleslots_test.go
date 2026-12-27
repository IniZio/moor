package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// threadOn starts the task of a chat thread, runs it on r1, and ends its agent's turn, which idles it.
func (k *keepRig) threadOn(id domain.TaskID) {
	k.t.Helper()
	ctx := context.Background()
	in := task.StartInput{ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann", InThread: true}
	if _, err := k.svc.StartByPerson(ctx, in); err != nil {
		k.t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}, {Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 1}} {
		if _, err := k.svc.Report(ctx, id, r); err != nil {
			k.t.Fatal(err)
		}
	}
	k.link.held = append(k.link.held, string(id))
	k.link.parts[string(id)] = append([]wire.ListedPart(nil), upParts...)
}

// Four idle thread tasks hold all four slots of a machine, with their Boxes up, for ten minutes; then their Boxes stop,
// and a fifth task starts.
func TestIdleThreadTasksHoldTheirSlotsForTenMinutesThenAFifthTaskStarts(t *testing.T) {
	k := newKeepRig(t)
	k.h.proto = wire.ProtoBox
	k.link.parts = map[string][]wire.ListedPart{}
	k.link.flip = true
	k.h.slots = 4
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	for _, id := range []domain.TaskID{"i1", "i2", "i3", "i4"} {
		k.threadOn(id)
		if !k.load(id).Idle() {
			k.t.Fatalf("%s = %+v, want it idle", id, k.load(id))
		}
	}
	k.queue("t5")
	k.clock.Advance(domain.ParkAfter - 1)
	k.expire()
	k.reconcile()
	k.placeOnce()
	if k.link.started("t5") || k.link.count(wire.KindBoxStop) != 0 {
		t.Fatalf("t5 started %v with %d Boxes stopped, want four idle tasks holding every slot and Box", k.link.started("t5"), k.link.count(wire.KindBoxStop))
	}
	k.clock.Advance(1)
	k.expire()
	k.reconcile()
	k.placeOnce()
	if !k.link.started("t5") || k.link.count(wire.KindBoxStop) != 4 {
		t.Fatalf("t5 started %v with %d Boxes stopped, want four parked and t5 placed", k.link.started("t5"), k.link.count(wire.KindBoxStop))
	}
}
