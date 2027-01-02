package machine

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// fenceLink keeps the fence of each op it is asked that carries one.
type fenceLink struct {
	*fakeLink
	sent []fenced
}

type fenced struct {
	op    wire.Kind
	fence wire.Fence
}

func (l *fenceLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if v := reflect.ValueOf(body); v.Kind() == reflect.Struct {
		if f := v.FieldByName("Fence"); f.IsValid() {
			l.mu.Lock()
			l.sent = append(l.sent, fenced{op, f.Interface().(wire.Fence)})
			l.mu.Unlock()
		}
	}
	return l.fakeLink.Open(ctx, op, body, out)
}

// sentTo is the ops sent under the launch of task, in order.
func (l *fenceLink) sentTo(task domain.TaskID) []wire.Kind {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []wire.Kind
	for _, s := range l.sent {
		if s.fence.Task == string(task) {
			out = append(out, s.op)
		}
	}
	return out
}

// lentRig is kai's task t1 running on r1 in kai's Box api, which runs and names t1: the runner lists the task's desk
// under the task's launch and the Box's main Box under the Box's own.
func lentRig(t *testing.T) (*keepRig, *fenceLink, domain.Box) {
	t.Helper()
	k, _ := makeRig(t, 2, wire.ProtoHeldBox)
	l := &fenceLink{fakeLink: k.link}
	k.h.link = l
	k.link.flip = true
	t.Cleanup(k.h.c.hold(k.h))
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	k.lentTask("t1", b.Key)
	k.link.parts[string(b.Key)] = []wire.ListedPart{{Name: "box", State: "running"}}
	k.link.held = append(k.link.held, string(b.Key))
	return k, l, b
}

// lentTask starts kai's task id in the held Box key, runs it on r1 and takes the Box's row for it.
func (k *keepRig) lentTask(id, key domain.TaskID) {
	k.t.Helper()
	ctx := context.Background()
	in := task.StartInput{ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "kai", InBox: key}
	if _, err := k.svc.StartByPerson(ctx, in); err != nil {
		k.t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := k.svc.Report(ctx, id, r); err != nil {
			k.t.Fatal(err)
		}
	}
	if err := k.mem.ClaimBox(ctx, key, id, k.clock.Now()); err != nil {
		k.t.Fatal(err)
	}
	k.link.held = append(k.link.held, string(id))
	k.link.parts[string(id)] = []wire.ListedPart{{Name: "desk", State: "running"}}
}

// boxOps runs each Box operation a task's agent or a person asks of task t1's main Box.
func (k *keepRig) boxOps() map[string]error {
	ctx := context.Background()
	out := map[string]error{}
	_, out["exec"] = k.h.c.BoxExec(ctx, "t1", domain.MainBox, domain.ExecStart{Command: "make test"})
	_, out["exec wait"] = k.h.c.BoxExecWait(ctx, "t1", domain.MainBox, 1, 0)
	_, out["exec kill"] = k.h.c.BoxExecKill(ctx, "t1", domain.MainBox, 1)
	_, out["shell"] = k.h.c.BoxShell(ctx, "t1", domain.MainBox, wire.Size{Cols: 80, Rows: 24})
	_, out["screen"] = k.h.c.BoxScreen(ctx, "t1", domain.MainBox, false)
	_, out["ssh"] = k.h.c.BoxSSH(ctx, "t1", domain.MainBox, heldKey, false)
	return out
}

var boxKinds = []wire.Kind{wire.KindBoxExec, wire.KindBoxExecWait, wire.KindBoxExecKill, wire.KindBoxShell, wire.KindBoxScreen, wire.KindBoxSSH}

func TestEveryBoxOperationOfATaskInAHeldBoxGoesToThatBox(t *testing.T) {
	k, l, b := lentRig(t)
	for op, err := range k.boxOps() {
		if err != nil {
			t.Errorf("%s in the held Box: %v", op, err)
		}
	}
	if got := l.sentTo(b.Key); !slices.Equal(got, boxKinds) {
		t.Errorf("ops sent to Box api are %v, want %v", got, boxKinds)
	}
	for _, op := range l.sentTo("t1") {
		if slices.Contains(boxKinds, op) {
			t.Errorf("%s was sent to the task's own launch, which has no Box", op)
		}
	}
	out, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "")
	if err != nil || out.Result != BoxWasRunning {
		t.Fatalf("start of main in the running held Box: %+v, %v, want it running", out, err)
	}
	if n := k.link.count(wire.KindBoxStart); n != 0 {
		t.Errorf("a start of the running held Box sent %d box.start, want none", n)
	}
}

func TestATaskWhoseHeldBoxNoLongerNamesItReachesNoBox(t *testing.T) {
	k, l, b := lentRig(t)
	if err := k.mem.FreeBox(context.Background(), b.Key, "t1", k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	const want = "This task worked in Box api, which it no longer holds."
	for op, err := range k.boxOps() {
		if we, ok := errors.AsType[*wire.Error](err); !ok || we.Code != wire.CodeRefused || we.Msg != want {
			t.Errorf("%s once the Box is given back: %v, want refused: %q", op, err, want)
		}
	}
	out, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "")
	if we, ok := errors.AsType[*wire.Error](err); !ok || we.Msg != want {
		t.Errorf("start of main once the Box is given back: %+v, %v, want refused: %q", out, err, want)
	}
	if got := append(l.sentTo(b.Key), l.sentTo("t1")...); slices.ContainsFunc(got, func(op wire.Kind) bool { return slices.Contains(boxKinds, op) || op == wire.KindBoxStart }) {
		t.Errorf("ops sent once the Box is given back: %v, want no Box op", got)
	}
}

func TestATaskInAHeldBoxCannotStopItNorStartAnotherBox(t *testing.T) {
	k, _, b := lentRig(t)
	ctx := context.Background()
	err := k.h.c.StopBox(ctx, "t1", domain.MainBox)
	if we, ok := errors.AsType[*wire.Error](err); !ok || we.Msg != "Box api belongs to kai, so this task cannot stop it." {
		t.Errorf("box.stop of the held Box: %v, want refused with its owner", err)
	}
	for _, c := range []struct {
		name  domain.BoxName
		fresh bool
	}{{"web", false}, {domain.MainBox, true}} {
		out, err := k.h.c.EnsureBox(ctx, "t1", c.name, c.fresh, "")
		if err != nil || out.Result != BoxStartFailed || out.Reason != "A task started in a held Box works in that Box only." {
			t.Errorf("start of Box %s fresh %v: %+v, %v, want refused", c.name, c.fresh, out, err)
		}
	}
	if n, m := k.link.count(wire.KindBoxStop), k.link.count(wire.KindBoxStart); n != 0 || m != 0 {
		t.Errorf("sent %d box.stop and %d box.start, want none", n, m)
	}
	if k.heldState(b.Key) != domain.HeldBoxRunning || k.link.boxState(string(b.Key)) != "running" {
		t.Errorf("Box api is %s, listed %s, want it running", k.heldState(b.Key), k.link.boxState(string(b.Key)))
	}
}

// asleep puts the held Box of key to sleep as its owner's sleep would, row and containers.
func (k *keepRig) asleep(key domain.TaskID) {
	k.t.Helper()
	if err := k.mem.MoveBox(context.Background(), key, domain.HeldBoxRunning, domain.HeldBoxAsleep, "", k.clock.Now()); err != nil {
		k.t.Fatal(err)
	}
	k.link.mu.Lock()
	k.link.parts[string(key)] = []wire.ListedPart{{Name: "box", State: "paused"}}
	k.link.mu.Unlock()
}

func TestStartingTheMainBoxOfATaskInAnAsleepHeldBoxWakesIt(t *testing.T) {
	k, l, b := lentRig(t)
	ctx := context.Background()
	k.asleep(b.Key)
	out, err := k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, "")
	if err != nil || out.Result != BoxStartedNow {
		t.Fatalf("start of main in the asleep held Box: %+v, %v, want started", out, err)
	}
	if got := l.sentTo(b.Key); !slices.Equal(got, []wire.Kind{wire.KindBoxStart}) || k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Fatalf("sent to Box api %v with the row %s, want one box.start and running", got, k.heldState(b.Key))
	}
	k.asleep(b.Key)
	k.link.mu.Lock()
	k.link.boxErr = &wire.Error{Code: wire.CodeRefused, Msg: "the disk is full"}
	k.link.mu.Unlock()
	out, err = k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, "")
	if want := "Box api could not wake: the disk is full"; err != nil || out.Result != BoxStartFailed || out.Reason != want {
		t.Fatalf("start of main in a held Box that cannot wake: %+v, %v, want refused: %q", out, err, want)
	}
}

func TestATaskEndingOrWaitingOnAPersonNeverPausesNorStopsItsHeldBox(t *testing.T) {
	k, l, b := lentRig(t)
	ctx := context.Background()
	if _, err := k.svc.Asked(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.TurnEnded, Run: 1, Turn: 1}); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(domain.ParkAfter)
	k.expire()
	k.pass()
	if !k.load("t1").GaveUpSlot() {
		t.Fatalf("t1 = %+v, want it waiting with its slot given up", k.load("t1"))
	}
	k.end("t1")
	for range 3 {
		k.clock.Advance(window)
		k.pass()
	}
	for _, op := range l.sentTo(b.Key) {
		t.Errorf("Box api was sent %s while its task waited and ended", op)
	}
	if k.heldState(b.Key) != domain.HeldBoxRunning || k.link.boxState(string(b.Key)) != "running" {
		t.Errorf("Box api is %s, listed %s, want it running", k.heldState(b.Key), k.link.boxState(string(b.Key)))
	}
}

func TestAPersonCannotDeleteNorSleepABoxATaskWorksIn(t *testing.T) {
	k, b := heldSleepRig(t, time.Hour)
	ctx := context.Background()
	if err := k.mem.ClaimBox(ctx, b.Key, "41", k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	const want = "Box api has task 41 working in it. End task 41 first, or wait for it to end."
	for name, act := range map[string]func(context.Context, domain.Person, string) error{"delete": k.h.c.DeleteBox, "sleep": k.h.c.SleepHeldBox} {
		if err := act(ctx, "kai", "api"); refusalOf(err) != want {
			t.Errorf("%s of a Box a task works in: %v, want %q", name, err, want)
		}
	}
	k.clock.Advance(2 * time.Hour)
	k.pass()
	if n := k.link.count(wire.KindBoxSleep); n != 0 || k.heldState(b.Key) != domain.HeldBoxRunning {
		t.Errorf("a Box a task works in, idle past its sleep_after: %d box.sleep, row %s, want it running", n, k.heldState(b.Key))
	}
}

func refusalOf(err error) string {
	if r, ok := errors.AsType[domain.BoxRefusal](err); ok {
		return string(r)
	}
	return ""
}

func TestAHeldBoxWithItsTaskTakesOneSlotAndStillOneOnceGivenBack(t *testing.T) {
	ctx := context.Background()
	k := holdRig(t, 1)
	k.link.flip = true
	k.h.c.cfg.Boxes = k.mem
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	k.lentTask("a1", b.Key)
	taken := func() domain.Room {
		t.Helper()
		m, err := k.h.c.cfg.Store.Machine(ctx, "r1")
		if err != nil {
			t.Fatal(err)
		}
		_, got, err := k.h.wakeable(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := taken(); got.Taken != 1 || got.Free != 0 {
		t.Errorf("with a1 working in Box api the room is %+v, want 1 taken of 1", got)
	}
	k.end("a1")
	if err := k.mem.FreeBox(ctx, b.Key, "a1", k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := taken(); got.Taken != 1 || got.Free != 0 || len(got.Boxes) != 1 {
		t.Errorf("once a1 ended and gave Box api back the room is %+v, want 1 taken of 1, by the Box", got)
	}
}

// inBox reads every task as started in the held Box key.
type inBox struct {
	Store
	key domain.TaskID
}

func (s inBox) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := s.Store.Load(ctx, id)
	t.InBox = s.key
	return t, err //nolint:wrapcheck // a test double
}

func TestACloneOfAnotherRepositoryByATaskInAHeldBoxLandsInThatBox(t *testing.T) {
	r, l := cloneRig(t, wire.Proto)
	b := r.holdBox("api", domain.HeldBoxRunning, "t1")
	r.h.c.cfg.Store = inBox{Store: r.h.c.cfg.Store, key: b.Key}
	if _, err := r.h.c.ForgeClone(context.Background(), "t1", docsRepo, "v1.2.0"); err != nil {
		t.Fatal(err)
	}
	if len(l.sent) != 1 || l.sent[0].Fence != heldFence(b.Key) {
		t.Fatalf("forge.clone sent %+v, want one under Box api's launch", l.sent)
	}
}

func TestAnEndedTaskInAHeldBoxIsWaitedOnUntilItsBoxIsFreeForADeleteOrTheNextTask(t *testing.T) {
	k, _, _ := lentRig(t)
	ctx := context.Background()
	k.h.c.cfg.Tick = time.Millisecond
	k.end("t1")
	ended := k.load("t1")
	const busy = "Box api has task t1 working in it. End task t1 first, or wait for it to end."
	if err := k.h.c.DeleteBox(ctx, "kai", "api"); refusalOf(err) != busy {
		t.Fatalf("delete of Box api as t1 ends: %v, want %q", err, busy)
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "kai", "api", false); refusalOf(err) == "" {
		t.Fatalf("a run in Box api as t1 ends: %v, want it refused", err)
	}
	freed := make(chan struct{})
	go func() { k.h.c.GivenBack(ctx, ended); close(freed) }()
	select {
	case <-freed:
		t.Fatal("the wait answered while Box api still names t1")
	case <-time.After(20 * time.Millisecond):
	}
	for i := 0; ; i++ {
		if i == 20 {
			t.Fatal("the wait did not answer once the host gave Box api back")
		}
		k.pass()
		select {
		case <-freed:
		case <-time.After(10 * time.Millisecond):
			continue
		}
		break
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "kai", "api", false); err != nil {
		t.Errorf("a run in Box api once the wait answered: %v, want it taken", err)
	}
	if err := k.h.c.DeleteBox(ctx, "kai", "api"); err != nil {
		t.Errorf("delete of Box api once the wait answered: %v, want it done", err)
	}
}
