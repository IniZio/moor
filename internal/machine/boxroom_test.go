package machine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// countLink runs each Box it starts, so the next listing shows it, and ends when done closes.
type countLink struct {
	*boxLink
	most int
}

func (l *countLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	s, err := l.boxLink.Open(ctx, op, body, out)
	if b, ok := body.(wire.BoxStart); ok && err == nil {
		l.set(b.Task, b.Name, "running")
	}
	return s, err
}

func (l *countLink) set(task, name, state string) {
	l.fakeLink.mu.Lock()
	defer l.fakeLink.mu.Unlock()
	part := cmp.Or(domain.BoxName(name), domain.MainBox).Part()
	ps := slices.DeleteFunc(slices.Clone(l.parts[task]), func(p wire.ListedPart) bool { return p.Name == part })
	l.parts[task] = append(ps, wire.ListedPart{Name: part, State: state})
	n := 0
	for _, ps := range l.parts {
		for _, p := range ps {
			if _, isBox := domain.BoxOfPart(p.Name); isBox && p.State == "running" {
				n++
			}
		}
	}
	l.most = max(l.most, n)
}

// countRig is a host of slots whose number counts Boxes, with tasks running on it and no Box.
func countRig(t *testing.T, slots int, tasks ...domain.TaskID) (*keepRig, *countLink) {
	t.Helper()
	k, b := lazyRig(t)
	l := &countLink{boxLink: b}
	k.link.parts, k.link.done = map[string][]wire.ListedPart{}, make(chan struct{})
	k.h.link, k.h.proto, k.h.slots, k.h.peer.RoomByBox = l, wire.ProtoNamedBox, slots, true
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Tick = 5 * time.Millisecond
	for _, id := range tasks {
		k.taskOn(id)
	}
	return k, l
}

type ensured struct {
	out BoxOutcome
	err error
}

func (k *keepRig) ask(id domain.TaskID, name domain.BoxName) chan ensured {
	got := make(chan ensured, 1)
	go func() {
		out, err := k.h.c.EnsureBox(context.Background(), id, name, false, "")
		got <- ensured{out, err}
	}()
	return got
}

func (k *keepRig) until(what string, is func() bool) {
	k.t.Helper()
	for range 1000 {
		if is() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	k.t.Fatalf("never came: %s", what)
}

func (k *keepRig) queued(id domain.TaskID) bool {
	return slices.ContainsFunc(domain.BoxStatesOf(k.mem.Events(id)), func(b domain.NamedBox) bool { return b.State == domain.BoxQueued })
}

func (k *keepRig) started(c chan ensured) {
	k.t.Helper()
	select {
	case e := <-c:
		if e.err != nil || e.out.Result == BoxStartFailed {
			k.t.Fatalf("the Box start answered %+v, %v, want it started", e.out, e.err)
		}
	case <-time.After(5 * time.Second):
		k.t.Fatalf("the Box start never answered; rows %q, %q", k.boxStates("t1"), k.boxStates("t2"))
	}
}

func TestTasksWithNoBoxTakeNoSlotBesideABox(t *testing.T) {
	k, _ := countRig(t, 1, "t1")
	k.started(k.ask("t1", "main"))
	for _, id := range []domain.TaskID{"t2", "t3", "t4"} {
		k.queue(id)
	}
	for range 4 {
		before := len(k.link.starts)
		k.reconcile()
		k.placeOnce()
		k.h.wg.Wait()
		if n := len(k.link.starts) - before; n > 1 {
			t.Fatalf("one pass started %d tasks, want at most one", n)
		}
	}
	for _, id := range []domain.TaskID{"t2", "t3", "t4"} {
		if !k.link.started(id) {
			t.Errorf("task %s has no Box and waits for the slot of another task's Box", id)
		}
	}
}

func TestTheSecondFirstBoxOnAFullHostWaitsAndGoesOnWhenTheFirstEnds(t *testing.T) {
	k, l := countRig(t, 1, "t1", "t2", "t3")
	k.started(k.ask("t1", "main"))
	second := k.ask("t2", "main")
	k.until("t2 waits", func() bool { return k.queued("t2") })
	k.clock.Advance(time.Second)
	third := k.ask("t3", "main")
	k.until("t3 waits", func() bool { return k.queued("t3") })
	if got := k.boxStates("t2"); len(got) != 1 || !strings.Contains(got[0], "task t1") || !strings.Contains(got[0], "starts by itself") {
		t.Errorf("t2's rows are %q, want one that names what it waits for", got)
	}
	l.set("t1", "main", "exited")
	k.started(second)
	if !k.queued("t3") {
		t.Error("the later ask did not wait behind the earlier one")
	}
	l.set("t2", "main", "exited")
	k.started(third)
	if l.most != 1 {
		t.Errorf("%d Boxes ran at once on a host of 1", l.most)
	}
}

// The slot frees between two passes of the host, so no pass has told yet that the answered task waits for it.
func TestAnAnsweredTasksBoxGetsTheFreedSlotBeforeAFirstBox(t *testing.T) {
	k, l := countRig(t, 1, "t1", "t2", "t3")
	l.set("t1", "main", "paused")
	answered := k.load("t1")
	answered.State, answered.Awaits = domain.Waiting, domain.AwaitsSlot
	if _, err := k.mem.Save(context.Background(), domain.TaskWrite{Task: answered}); err != nil {
		t.Fatal(err)
	}
	l.set("t2", "main", "running")
	third := k.ask("t3", "main")
	k.until("t3 waits", func() bool { return k.queued("t3") })
	l.set("t2", "main", "exited")
	select {
	case e := <-third:
		t.Fatalf("t3's Box took the slot the answered task waits for: %+v, %v", e.out, e.err)
	case <-time.After(20 * k.h.c.cfg.Tick):
	}
	l.set("t1", "main", "exited")
	k.started(third)
}

func TestACancelledTaskStopsWaitingForASlot(t *testing.T) {
	k, l := countRig(t, 1, "t1", "t2", "t3")
	k.started(k.ask("t1", "main"))
	second := k.ask("t2", "main")
	k.until("t2 waits", func() bool { return k.queued("t2") })
	third := k.ask("t3", "main")
	k.until("t3 waits", func() bool { return k.queued("t3") })
	if _, err := k.svc.Cancel(context.Background(), "t2"); err != nil {
		t.Fatal(err)
	}
	if e := <-second; e.err == nil {
		t.Errorf("the cancelled task's start answered %+v, want an error", e.out)
	}
	l.set("t1", "main", "exited")
	k.started(third)
}

func TestAWaitForASlotGoesOnOnAnotherLinkInItsOldOrder(t *testing.T) {
	k, l := countRig(t, 1, "t1", "t2", "t3")
	k.started(k.ask("t1", "main"))
	third := k.ask("t3", "main")
	k.until("t3 waits", func() bool { return k.queued("t3") })
	k.clock.Advance(time.Second)
	second := k.ask("t2", "main")
	k.until("t2 waits", func() bool { return k.queued("t2") })
	close(k.link.done)
	for _, c := range []chan ensured{second, third} {
		if e := <-c; e.err == nil {
			t.Fatalf("a start on the ended link answered %+v, want an error", e.out)
		}
	}
	k.link.done = make(chan struct{})
	old := k.h
	k.h = &holding{c: old.c, id: old.id, link: l, log: old.log, proto: old.proto, slots: old.slots, peer: old.peer, starting: map[domain.TaskID]bool{}}
	t.Cleanup(k.h.c.hold(k.h))
	l.set("t1", "main", "exited")
	k.h.askCutStarts(context.Background())
	k.until("t3's Box started", func() bool { return slices.Contains(l.tasksSent(), "t3") })
	if !k.queued("t2") || slices.Contains(l.tasksSent(), "t2") {
		t.Errorf("sent starts of %v, want t2 to wait behind t3", l.tasksSent())
	}
	if n := len(k.boxStates("t2")); n != 1 {
		t.Errorf("t2 has %d Box rows after the restart, want the one that says it waits", n)
	}
	l.set("t3", "main", "exited")
	k.until("t2's Box started", func() bool { return slices.Contains(l.tasksSent(), "t2") })
	k.h.wg.Wait()
}

func (l *countLink) tasksSent() []string {
	var out []string
	for _, s := range l.sent() {
		out = append(out, s.Task)
	}
	return out
}

func TestATaskWithABoxIsRefusedAnotherOnAFullHost(t *testing.T) {
	k, _ := countRig(t, 1, "t1")
	k.started(k.ask("t1", "main"))
	e := <-k.ask("t1", "web")
	if e.err != nil || e.out.Result != BoxStartFailed || !strings.Contains(e.out.Reason, "does not wait for another") {
		t.Errorf("got %+v, %v, want the second Box refused with why", e.out, e.err)
	}
}

func TestATaskThatDeclaresTwoBoxesGetsRoomForBothAtItsFirst(t *testing.T) {
	k, l := countRig(t, 2, "t1")
	k.runHolding("t2", 2)
	l.set("t2", "main", "exited")
	k.started(k.ask("t1", "main"))
	pair := k.ask("t2", "main")
	k.until("t2 waits", func() bool { return k.queued("t2") })
	l.set("t1", "main", "exited")
	k.started(pair)
	late := k.ask("t1", "main")
	k.until("t1 waits", func() bool { return k.queued("t1") })
	k.started(k.ask("t2", "web"))
	l.set("t2", "main", "exited")
	l.set("t2", "web", "exited")
	k.started(late)
	if l.most > 2 {
		t.Errorf("%d Boxes ran at once on a host of 2", l.most)
	}
}

func TestStoppingABoxThatWaitsForASlotEndsItsWait(t *testing.T) {
	k, _ := countRig(t, 1, "t1", "t2")
	k.started(k.ask("t1", "main"))
	second := k.ask("t2", "main")
	k.until("t2 waits", func() bool { return k.queued("t2") })
	if err := k.h.c.StopBox(context.Background(), "t2", "main"); err != nil {
		t.Fatal(err)
	}
	if e := <-second; e.err != nil || e.out.Result != BoxStartFailed || k.queued("t2") {
		t.Errorf("got %+v, %v, want the wait ended", e.out, e.err)
	}
}

func TestAWakeNeedsRoomOnlyForTheBoxesItWakes(t *testing.T) {
	u := useOf([]domain.Task{{ID: "t1", State: domain.Running}}, []wire.ListedTask{{
		Fence: wire.Fence{Task: "t1"}, Parts: []wire.ListedPart{{Name: "box", State: "running"}},
	}}, nil, nil)
	w := wakeLine{t: domain.Task{ID: "t2"}}
	for n, paused := range [][]domain.BoxName{nil, {"main"}, {"main", "web"}} {
		if got := u.wakeAdds(w, paused); got != n {
			t.Errorf("a wake of %d Boxes takes %d slots", n, got)
		}
	}
	if u.taken != 1 || !slices.Equal(u.holders, []domain.TaskID{"t1"}) {
		t.Errorf("the host counts %d slots of %v, want t1's one Box", u.taken, u.holders)
	}
}
