package machine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// claimRig is r1 of one slot, linked here with a runner that reads TaskStart.In, and kai's Box api running on it with
// its main Box listed, so the Box holds the host's one slot.
func claimRig(t *testing.T) (*keepRig, domain.Box) {
	t.Helper()
	k := holdRig(t, 1)
	k.h.proto = wire.ProtoClaim
	k.link.flip = true
	t.Cleanup(k.h.c.hold(k.h))
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	k.link.held = append(k.link.held, string(b.Key))
	k.link.parts[string(b.Key)] = []wire.ListedPart{{Name: "box", State: "running"}}
	return k, b
}

// queueIn queues kai's task id in the held Box key, as a start that names the Box does.
func (k *keepRig) queueIn(id, key domain.TaskID) {
	k.t.Helper()
	in := task.StartInput{ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "kai", InBox: key}
	if _, err := k.svc.StartByPerson(context.Background(), in); err != nil {
		k.t.Fatal(err)
	}
}

// startsOf is the task.start of id the runner was sent, in order.
func (k *keepRig) startsOf(id domain.TaskID) []wire.TaskStart {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(k.link.starts), func(s wire.TaskStart) bool { return s.Task != string(id) })
}

// listDesk has the runner list the desk of id, as it does once the task is up.
func (k *keepRig) listDesk(id domain.TaskID) {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	k.link.held = append(k.link.held, string(id))
	k.link.parts[string(id)] = []wire.ListedPart{{Name: "desk", State: "running"}}
}

func (k *keepRig) unlist(id domain.TaskID) {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	k.link.held = slices.DeleteFunc(k.link.held, func(h string) bool { return h == string(id) })
}

func (k *keepRig) room() domain.Room {
	k.t.Helper()
	ctx := context.Background()
	m, err := k.h.c.cfg.Store.Machine(ctx, "r1")
	if err != nil {
		k.t.Fatal(err)
	}
	_, got, err := k.h.wakeable(ctx, m)
	if err != nil {
		k.t.Fatal(err)
	}
	return got
}

func inBoxStart(s wire.TaskStart, key domain.TaskID) bool {
	return s.In != nil && *s.In == heldFence(key) && s.LazyBox
}

func TestAStartInARunningHeldBoxOnAFullHostIsSentAtOnceWithTheBoxAsItsIn(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.place()
	starts := k.startsOf("t1")
	if len(starts) != 1 || !inBoxStart(starts[0], b.Key) {
		t.Fatalf("t1 was sent %+v, want one lazy start in Box api's launch", starts)
	}
	if n := k.link.count(wire.KindBoxStart); n != 0 {
		t.Errorf("a start in a running Box sent %d box.start, want none", n)
	}
	if got, _ := k.boxRow(b.Key); got.Task != "t1" || got.Holds != b.Holds+1 {
		t.Errorf("Box api reads task %q with holds %d, want t1 and %d", got.Task, got.Holds, b.Holds+1)
	}
	want := []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady, Detail: "Box api of kai"}}
	if got := domain.BoxStatesOf(k.mem.Events("t1")); !slices.Equal(got, want) {
		t.Errorf("t1's Boxes read %+v, want %+v", got, want)
	}
}

func TestAStartInAHeldBoxCarriesTheSetupLineAndItsMainIsReadyWithTheHolderAtTheStart(t *testing.T) {
	k, b := claimRig(t)
	k.h.c.cfg.Setup = func(context.Context, domain.Task) (string, error) { return "make setup", nil }
	k.queueIn("t1", b.Key)
	k.place()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("t1 is %s after its start, want running", got.State)
	}
	k.link.mu.Lock()
	starts := slices.Clone(k.link.starts)
	k.link.mu.Unlock()
	if len(starts) != 1 || starts[0].Setup != "make setup" || starts[0].In == nil || *starts[0].In != heldFence(b.Key) {
		t.Fatalf("t1's starts are %+v, want one in Box api with the line", starts)
	}
	if n := k.link.count(wire.KindBoxStart); n != 0 {
		t.Errorf("t1's start sent %d box.start, want none: the runner ran the line in the start", n)
	}
	want := domain.NamedBox{Name: domain.MainBox, State: domain.BoxReady, Detail: "Box api of kai"}
	if boxes := domain.BoxStatesOf(k.mem.Events("t1")); !slices.Contains(boxes, want) {
		t.Errorf("t1's Boxes read %+v, want %+v", boxes, want)
	}
}

func TestAStartInAHeldBoxIsTakenAtOnceByTheCopyThatHoldsItsHost(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.h.c.TakeBoxes(context.Background(), "r1")
	k.h.wg.Wait()
	if starts := k.startsOf("t1"); len(starts) != 1 || !inBoxStart(starts[0], b.Key) {
		t.Fatalf("t1 was sent %+v with no pass, want one start in Box api", starts)
	}
}

func TestATaskInAHeldBoxIsNeverPlacedOnAnotherHost(t *testing.T) {
	k := holdRig(t, 2)
	k.h.proto = wire.ProtoClaim
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	if err := k.mem.SetBoxState(context.Background(), b.Key, "r2", domain.HeldBoxRunning, k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	k.queueIn("t1", b.Key)
	k.place()
	k.place()
	if got := k.load("t1"); got.State != domain.Queued || len(k.startsOf("t1")) != 0 {
		t.Fatalf("a task in a Box on r2 is %s on r1 with %d starts, want queued", got.State, len(k.startsOf("t1")))
	}
}

func TestTwoStartsInOneBoxAtOnceGiveItToOneTask(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.queueIn("t2", b.Key)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { k.h.c.TakeBoxes(context.Background(), "r1") })
	}
	wg.Go(func() {
		if err := k.h.place(context.Background()); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	k.h.wg.Wait()
	got, _ := k.boxRow(b.Key)
	if n := len(k.startsOf("t1")) + len(k.startsOf("t2")); n != 1 || got.Task != "t1" || got.Holds != b.Holds+1 {
		t.Fatalf("%d starts, Box api reads %q with holds %d, want t1 alone to take it once", n, got.Task, got.Holds)
	}
	want := domain.NoteText(domain.PhaseQueuedForMachine, "Box api has task t1 working in it. This task starts once that one ends.")
	if got := k.load("t2"); got.State != domain.Queued || !slices.Contains(k.noteTexts("t2"), want) {
		t.Errorf("t2 is %s with notes %q, want queued with %q", got.State, k.noteTexts("t2"), want)
	}
}

func TestATaskThatEndsInAHeldBoxGoesAndGivesTheBoxBackInOnePass(t *testing.T) {
	k, b := claimRig(t)
	before := k.room()
	k.queueIn("t1", b.Key)
	k.place()
	k.listDesk("t1")
	k.end("t1")
	if got := k.load("t1"); !got.KeepUntil.Equal(k.clock.Now()) {
		t.Errorf("a done task in a held Box keeps its containers until %v, want none past its end at %v", got.KeepUntil, k.clock.Now())
	}
	k.pass()
	if !slices.Contains(k.link.rels, "t1") || slices.Contains(k.link.rels, string(b.Key)) {
		t.Errorf("released %v, want t1's launch and never Box api's", k.link.rels)
	}
	if slices.Contains(k.link.stops, string(b.Key)) || k.link.boxState(string(b.Key)) != "running" {
		t.Errorf("Box api was stopped: %v, listed %s", k.link.stops, k.link.boxState(string(b.Key)))
	}
	got, _ := k.boxRow(b.Key)
	if got.Task != "" || got.Holds != b.Holds+2 || got.State != domain.HeldBoxRunning {
		t.Errorf("after one pass Box api reads %+v, want it running with no task and holds %d", got, b.Holds+2)
	}
	k.unlist("t1")
	if after := k.room(); after.Taken != before.Taken || after.Free != before.Free {
		t.Errorf("the host's room is %+v once t1 ended, want it as before: %+v", after, before)
	}
}

func TestAReopenedTaskInAHeldBoxTakesItAgainOrSaysWhyItWaits(t *testing.T) {
	k, b := claimRig(t)
	ctx := context.Background()
	k.queueIn("t1", b.Key)
	k.place()
	k.listDesk("t1")
	k.end("t1")
	k.pass()
	k.unlist("t1")
	k.queueIn("t2", b.Key)
	k.place()
	if _, err := k.svc.Reopen(ctx, "t1", domain.MessageData{Role: "user", By: "kai", Text: "and the docs"}); err != nil {
		t.Fatal(err)
	}
	k.place()
	k.place()
	want := domain.NoteText(domain.PhaseQueuedForMachine, "Box api has task t2 working in it. This task starts once that one ends.")
	if got := k.load("t1"); got.State != domain.Queued || len(k.startsOf("t1")) != 1 || countOf(k.noteTexts("t1"), want) != 1 {
		t.Fatalf("reopened t1 is %s with %d starts and notes %q, want queued with one note %q", got.State, len(k.startsOf("t1")), k.noteTexts("t1"), want)
	}
	k.listDesk("t2")
	k.end("t2")
	k.pass()
	k.unlist("t2")
	k.place()
	if starts := k.startsOf("t1"); len(starts) != 2 || !inBoxStart(starts[1], b.Key) {
		t.Fatalf("t1 was sent %+v once Box api was free, want its second start in the Box", starts)
	}
}

func countOf(texts []string, want string) int {
	n := 0
	for _, s := range texts {
		if s == want {
			n++
		}
	}
	return n
}

func TestATaskQueuedInABoxThatFailedFailsWithTheSentence(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	if err := k.mem.MoveBox(context.Background(), b.Key, domain.HeldBoxRunning, domain.HeldBoxFailed, "the disk broke", k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	k.place()
	const want = "Box api failed, so a task cannot start in it: the disk broke"
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != want || len(k.startsOf("t1")) != 0 {
		t.Fatalf("t1 is %s, %q, with %d starts, want failed with %q", got.State, got.Failure, len(k.startsOf("t1")), want)
	}
}

func TestATaskInABoxOnAHostWithAnOldRunnerWaitsWithASentence(t *testing.T) {
	k, b := claimRig(t)
	k.h.proto = wire.ProtoHeldBox
	k.queueIn("t1", b.Key)
	k.place()
	k.place()
	want := domain.NoteText(domain.PhaseQueuedForRunner, "Box api's host r1 is updating its runner. The task starts once it has updated.")
	if got, _ := k.boxRow(b.Key); got.Task != "" || len(k.startsOf("t1")) != 0 || countOf(k.noteTexts("t1"), want) != 1 {
		t.Fatalf("Box api reads %q, t1 has %d starts and notes %q, want it waiting with one note %q", got.Task, len(k.startsOf("t1")), k.noteTexts("t1"), want)
	}
}

// hostNamed is a store whose host r1 is engine-03 with the room m.
type hostNamed struct {
	Store
	m domain.Machine
}

func (s hostNamed) Machine(context.Context, domain.RunnerID) (domain.Machine, error) { return s.m, nil }

func TestEachBoxATaskCannotStartInIsRefusedWithItsSentence(t *testing.T) {
	k, b := claimRig(t)
	ctx := context.Background()
	if got, err := k.h.c.BoxToStartIn(ctx, "kai", "api", false); err != nil || got.Key != b.Key {
		t.Fatalf("kai's running Box api: %+v, %v, want it", got, err)
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "mia", "api", false); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("mia's start in a Box named api she does not hold: %v, want not found", err)
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "mia", "1", false); !errors.Is(err, domain.ErrNotBoxOwner) {
		t.Errorf("mia's start in kai's Box by its id: %v, want not its owner", err)
	}
	asleep := k.holdBox("web", domain.HeldBoxAsleep, "")
	if got, err := k.h.c.BoxToStartIn(ctx, "kai", "web", false); err != nil || got.Key != asleep.Key {
		t.Errorf("a start in asleep Box %s: %+v, %v, want it", asleep.Name, got, err)
	}
	if err := k.mem.ClaimBox(ctx, b.Key, "41", k.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := k.h.c.BoxToStartIn(ctx, "kai", "api", false); refusalOf(err) != "Box api has task 41 working in it. Start this task with wait and it starts when that one ends, or start it in another Box." {
		t.Errorf("a second start in Box api: %v", err)
	}
	old := k.holdBox("db", domain.HeldBoxRunning, "")
	k.h.c.cfg.Store = hostNamed{Store: k.h.c.cfg.Store, m: domain.Machine{ID: "r1", Name: "engine-03", Room: &domain.Room{Proto: wire.ProtoHeldBox}}}
	if _, err := k.h.c.BoxToStartIn(ctx, "kai", "db", false); refusalOf(err) != "Box db's host engine-03 is updating its runner. Start the task once it has updated." {
		t.Errorf("a start in Box %s on a host with an old runner: %v", old.Name, err)
	}
}

// boxBeforeRunning fails unless id reads running with a row before it that says its main Box is ready: an agent that
// runs may use its Box at once.
func (k *keepRig) boxBeforeRunning(id domain.TaskID) {
	k.t.Helper()
	if got := k.load(id); got.State != domain.Running {
		k.t.Fatalf("%s is %s, want running", id, got.State)
	}
	rows := k.mem.Events(id)
	ready := slices.IndexFunc(rows, func(r domain.EventRow) bool { return r.Kind == domain.KindBox })
	running := slices.IndexFunc(rows, func(r domain.EventRow) bool {
		return r.Kind == domain.KindState && strings.Contains(string(r.Data), `"to":"`+domain.Running.String()+`"`)
	})
	if ready < 0 || running < 0 || ready > running {
		k.t.Errorf("%s has its Box at row %d and runs at row %d, want the Box first", id, ready, running)
	}
}

func TestATaskInAHeldBoxHasItsBoxBeforeItRuns(t *testing.T) {
	k, b := claimRig(t)
	k.queueIn("t1", b.Key)
	k.place()
	k.boxBeforeRunning("t1")
}

func TestATaskInAHeldBoxWhoseSessionSpeaksBeforeItsStartIsAnsweredHasItsBoxFirst(t *testing.T) {
	k, b := claimRig(t)
	ctx := context.Background()
	k.queueIn("t1", b.Key)
	if _, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"}); err != nil {
		t.Fatal(err)
	}
	k.h.line(ctx, wire.TaskWatchLine{Fence: wire.Fence{Task: "t1", Run: 1}, Part: wire.SessionPart, State: wire.SessionWorking, Turn: 1})
	k.boxBeforeRunning("t1")
}
