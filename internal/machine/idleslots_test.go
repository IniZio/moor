package machine

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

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

// sentTo tells whether a line holding text went to task id.
func (k *keepRig) sentTo(id domain.TaskID, text string) bool {
	return slices.ContainsFunc(k.link.sends, func(s wire.TermSend) bool { return s.Task == string(id) && strings.Contains(s.Text, text) })
}

// A message to an idle thread task that gave up its slot, while four other tasks hold all four slots, waits with the task
// for its slot, as an answer to a parked task does: nothing is typed until the slot is back, and then the message is. The
// task then runs and idles as its runner reports the agent's session.
func TestAMessageToAParkedThreadTaskIsTypedOnlyOnceItsSlotIsBack(t *testing.T) {
	k := newKeepRig(t)
	k.h.proto = wire.Proto
	k.link.parts = map[string][]wire.ListedPart{}
	k.link.flip = true
	k.h.slots = 4
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.threadOn("i1")
	k.clock.Advance(domain.ParkAfter)
	k.expire()
	k.reconcile()
	busy := []domain.TaskID{"t2", "t3", "t4", "t5"}
	for _, id := range busy {
		k.queue(id)
	}
	k.placeOnce()
	for _, id := range busy {
		if !k.link.started(id) {
			t.Fatalf("%s not started, want four tasks on the four slots i1 gave up", id)
		}
	}
	said := domain.MessageData{Role: domain.RolePerson, By: "mei", Text: "and the header", Source: domain.SourceTyped, ID: "line-header", Held: domain.HeldScreen}
	if _, err := k.svc.Hear(context.Background(), "i1", said); err != nil {
		t.Fatal(err)
	}
	k.tickOnce()
	if got := k.load("i1"); got.State != domain.Waiting || !got.WantsSlot() || k.sentTo("i1", "and the header") {
		t.Fatalf("i1 = %s awaits %q, line typed %v; want it waiting for its slot with the line held", got.State, got.Awaits, k.sentTo("i1", "and the header"))
	}
	if _, err := k.svc.Cancel(context.Background(), "t2"); err != nil {
		t.Fatal(err)
	}
	k.placeOnce()
	k.h.retypeWakeLines(context.Background())
	if got := k.load("i1"); got.State != domain.Running || !k.sentTo("i1", "and the header") {
		t.Fatalf("i1 = %s, line typed %v; want it running with the line typed once its slot is back", got.State, k.sentTo("i1", "and the header"))
	}
	k.followsReports("i1")
}

// A key in the terminal of a thread task that gave up its slot, which stores no line, has it wait for its slot. The slot
// comes back with no message to type, and when the runner reports no turn the task is idle again once
// domain.TurnBeginsWithin passes, counted from the slot coming back, not from the key.
func TestAParkedThreadWokenWithNothingToTypeIsIdleAgainWhenNoTurnBegins(t *testing.T) {
	k := newKeepRig(t)
	k.h.proto = wire.Proto
	k.link.parts = map[string][]wire.ListedPart{}
	k.link.flip = true
	k.h.slots = 1
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.threadOn("i1")
	k.clock.Advance(domain.ParkAfter)
	k.expire()
	k.reconcile()
	if _, err := k.svc.Steer(context.Background(), "i1"); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(9 * time.Minute)
	k.placeOnce()
	k.expire()
	if got := k.load("i1"); got.State != domain.Running {
		t.Fatalf("i1 = %s awaits %q once its slot is back, want running", got.State, got.Awaits)
	}
	k.clock.Advance(domain.TurnBeginsWithin)
	k.expire()
	if got := k.load("i1"); !got.Idle() || got.HoldsNoSlot() || got.IdleUntil.IsZero() {
		t.Fatalf("i1 = %s awaits %q, park at %v; want idle with its slot and a park time", got.State, got.Awaits, got.IdleUntil)
	}
}

// followsReports has the runner report the agent of task id working on turn 2 and then ending it: the task runs, then
// idles with its slot.
func (k *keepRig) followsReports(id domain.TaskID) {
	k.t.Helper()
	for _, r := range []task.Report{{Kind: task.Working, Run: 1, Runner: "r1", Turn: 1}, {Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 2}} {
		if _, err := k.svc.Report(context.Background(), id, r); err != nil {
			k.t.Fatal(err)
		}
		got, working := k.load(id), r.Kind == task.Working
		if idle := got.Idle() && !got.HoldsNoSlot(); working && got.State != domain.Running || !working && !idle {
			k.t.Fatalf("after report %d %s = %s awaits %q, want running while the agent works and idle with its slot after", r.Kind, id, got.State, got.Awaits)
		}
	}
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
