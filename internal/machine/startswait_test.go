package machine

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// slotStore counts slots as the store does: a task waiting for the tasks it started holds none.
type slotStore struct{ readStore }

func (s slotStore) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	on, _ := s.TasksOn(ctx, id)
	n := 0
	for _, t := range on {
		if !t.WaitsForStarted() {
			n++
		}
	}
	return domain.Machine{ID: id, Running: n}, nil
}

func (s slotStore) Machines(ctx context.Context) ([]domain.Machine, error) {
	m, err := s.Machine(ctx, "r1")
	return []domain.Machine{m}, err
}

func TestAWaitForStartedTasksEndsAtItsTimeOnAMachineWithNoSlotHeld(t *testing.T) {
	k, _ := startsRig(t)
	k.svc = task.New(k.mem, k.clock, task.Config{TimeLimit: limit, KeepWindow: window, AskExpiry: window})
	k.h.c.cfg.Tasks = k.svc
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.StartsEnded, Run: k.load("t1").Run}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.WaitForStarted(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(window)
	k.expire()
	if got := k.load("t1"); got.State != domain.Failed {
		t.Fatalf("t1 is %s past its wait, want failed", got.State)
	}
}

// startsRig is a one-slot machine running t1, which waits for the tasks it started, whose ends ended says.
func startsRig(t *testing.T) (*keepRig, *bool) {
	t.Helper()
	k := boxRig(t, wire.ProtoBox)
	k.h.slots = 1
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ended := false
	k.h.c.cfg.StartsEnded = func(_ context.Context, id domain.TaskID) (string, bool, error) {
		if !ended {
			return "", false, nil
		}
		return domain.StartsEndedPrefix + " Docs #t2 done, no result published.", true, nil
	}
	if _, err := k.svc.WaitForStarted(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	return k, &ended
}

func (k *keepRig) placeOnce() {
	k.t.Helper()
	if err := k.h.place(context.Background()); err != nil {
		k.t.Fatal(err)
	}
	k.h.wg.Wait()
}

func TestATaskWaitingForTheTasksItStartedStopsItsBoxAndFreesItsSlot(t *testing.T) {
	k, _ := startsRig(t)
	k.reconcile()
	if n := k.link.count(wire.KindBoxStop); n != 1 {
		t.Fatalf("box.stop sent %d times, want once for the waiting task", n)
	}
	if k.link.count(wire.KindTaskStop) != 0 || len(k.link.rels) != 0 {
		t.Fatal("the wait removed the task's desk")
	}
	if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: "t3", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.placeOnce()
	if !k.link.started("t3") {
		t.Fatal("a one-slot machine did not place t3 while t1 waits for its started tasks")
	}
}

func TestAWaitingTaskWakesWithTheLineOnceItsStartedTasksEndAndASlotIsFree(t *testing.T) {
	k, ended := startsRig(t)
	k.placeOnce()
	if got := k.load("t1"); !got.WaitsForStarted() || len(k.link.sends) != 0 {
		t.Fatalf("t1 is %s with %d lines typed before its started tasks ended", got.State, len(k.link.sends))
	}
	if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: "t3", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.placeOnce()
	*ended = true
	k.placeOnce()
	if got := k.load("t1"); !got.WaitsForStarted() || len(k.link.sends) != 0 {
		t.Fatalf("t1 is %s with %d lines typed while t3 holds the one slot", got.State, len(k.link.sends))
	}
	if _, err := k.svc.Cancel(context.Background(), "t3"); err != nil {
		t.Fatal(err)
	}
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("t1 is %s once the slot freed, want running", got.State)
	}
	if len(k.link.sends) != 1 || !strings.HasPrefix(k.link.sends[0].Text, domain.StartsEndedPrefix) || k.link.sends[0].Task != "t1" {
		t.Fatalf("typed %+v, want the one line of how its started tasks ended", k.link.sends)
	}
	k.placeOnce()
	if len(k.link.sends) != 1 {
		t.Fatalf("the line was typed %d times", len(k.link.sends))
	}
}
