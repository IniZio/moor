package machine

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// parkedRig is a one-slot machine running t1, which asked a person and waited until it gave up its slot.
func parkedRig(t *testing.T) *keepRig {
	t.Helper()
	k := boxRig(t, wire.ProtoBox)
	k.h.slots = 1
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	if _, err := k.svc.Asked(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.TurnEnded, Run: k.load("t1").Run, Turn: 1}); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(domain.ParkAfter)
	k.expire()
	if !k.load("t1").GaveUpSlot() {
		t.Fatalf("t1 = %+v, want its slot given up", k.load("t1"))
	}
	return k
}

func (k *keepRig) queue(id domain.TaskID) {
	k.t.Helper()
	in := task.StartInput{ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}
	if _, err := k.svc.StartByPerson(context.Background(), in); err != nil {
		k.t.Fatal(err)
	}
}

func TestATaskThatWaitsLongForAPersonStopsItsBoxAndLetsAQueuedTaskStart(t *testing.T) {
	k := parkedRig(t)
	k.reconcile()
	if k.link.count(wire.KindBoxStop) != 1 || k.link.count(wire.KindTaskStop) != 0 || len(k.link.rels) != 0 {
		t.Fatal("want its Box stopped once and its desk kept")
	}
	k.queue("t3")
	k.placeOnce()
	if !k.link.started("t3") {
		t.Fatal("the one slot stayed taken")
	}
}

func TestAnAnsweredTaskGetsItsSlotBeforeAQueuedOneAndThenItsAnswer(t *testing.T) {
	k := parkedRig(t)
	k.queue("t3")
	k.placeOnce()
	k.queue("t4")
	typed := 0
	k.h.c.cfg.AnswersDue = func(_ context.Context, _ domain.TaskID, send func(int64, string) error) (int, error) {
		if typed > 0 {
			return 0, nil
		}
		typed++
		return 1, send(1, "moor answer to ask 1: yes")
	}
	if _, err := k.svc.Answered(context.Background(), "t1", "ann", 0); err != nil {
		t.Fatal(err)
	}
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Waiting || len(k.link.sends) != 0 {
		t.Fatalf("t1 is %s with %d lines typed while t3 holds the slot", got.State, len(k.link.sends))
	}
	if _, err := k.svc.Cancel(context.Background(), "t3"); err != nil {
		t.Fatal(err)
	}
	k.placeOnce()
	if k.load("t1").State != domain.Running || k.link.started("t4") {
		t.Fatalf("t1 is %s and t4 started %v, want t1 first", k.load("t1").State, k.link.started("t4"))
	}
	k.h.retypeWakeLines(context.Background())
	if s := k.link.sends; len(s) != 1 || s[0].Text != "moor answer to ask 1: yes" || s[0].ID == "" {
		t.Fatalf("typed %+v, want the answer once under an id", s)
	}
}

func TestALineOwedForASlotGivenBackIsTypedOnALaterTick(t *testing.T) {
	k := parkedRig(t)
	fail := true
	k.h.c.cfg.AnswersDue = func(context.Context, domain.TaskID, func(int64, string) error) (int, error) {
		if fail {
			return 0, errors.New("the link moved")
		}
		return 0, nil
	}
	if _, err := k.h.c.holder(context.Background(), "t1"); !errors.Is(err, domain.ErrSlotGivenUp) {
		t.Fatalf("err = %v, want a Box refused", err)
	}
	k.placeOnce()
	if got := k.load("t1"); !got.WaitsForPerson() || got.HoldsNoSlot() || len(k.link.sends) != 0 {
		t.Fatalf("t1 = %+v with %d lines, want its slot back and the line owed", got, len(k.link.sends))
	}
	fail = false
	typing := true
	k.h.c.cfg.Typing = func(domain.TaskID) bool { return typing }
	k.h.retypeWakeLines(context.Background())
	if len(k.link.sends) != 0 {
		t.Fatalf("typed %+v into a person's line", k.link.sends)
	}
	typing = false
	k.h.retypeWakeLines(context.Background())
	k.h.retypeWakeLines(context.Background())
	texts := []string{}
	for _, s := range k.link.sends {
		texts = append(texts, s.Text)
	}
	if !slices.Equal(texts, []string{domain.SlotBackLine}) {
		t.Fatalf("typed %q, want the line once", texts)
	}
}

// A Box call of a task that gave up its slot takes the slot back by itself once. Once the task parks again, the next call
// is refused with a line to reply and end the turn, and no slot comes, until a person answers.
func TestABoxCallTakesTheSlotBackByItselfOnceUntilAPersonAnswers(t *testing.T) {
	k := parkedRig(t)
	ctx := context.Background()
	if _, err := k.h.c.holder(ctx, "t1"); !errors.Is(err, domain.ErrSlotGivenUp) {
		t.Fatalf("err = %v, want a Box refused while the slot comes", err)
	}
	k.placeOnce()
	if got := k.load("t1"); got.HoldsNoSlot() {
		t.Fatalf("t1 = %+v, want its slot back", got)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.TurnEnded, Run: k.load("t1").Run, Turn: 2}); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(domain.ParkAfter)
	k.expire()
	if _, err := k.h.c.holder(ctx, "t1"); !errors.Is(err, domain.ErrParkedUntilReply) {
		t.Fatalf("err = %v, want the task parked until a person replies", err)
	}
	k.placeOnce()
	if got := k.load("t1"); !got.HoldsNoSlot() || got.WantsSlot() {
		t.Fatalf("t1 = %+v, want it parked with no slot asked", got)
	}
	if _, err := k.svc.Answered(ctx, "t1", "ann", 0); err != nil {
		t.Fatal(err)
	}
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("t1 is %s after the answer, want running", got.State)
	}
}
