package machine

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

// window is the keep window, and limit a time limit no keep test runs into while its task runs.
const (
	window = 24 * time.Hour
	limit  = 3 * window
)

// readStore is the machine's Store as far as reconcile reads it: the tasks in memory, none placed.
type readStore struct {
	Store
	mem  *tasktest.Memory
	name string
}

func (s readStore) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	return s.mem.Load(ctx, id) //nolint:wrapcheck // a test double
}

func (s readStore) HasNewer(ctx context.Context, t domain.Task) (bool, error) {
	return s.mem.HasNewer(ctx, t) //nolint:wrapcheck // a test double
}

func (s readStore) TasksOn(_ context.Context, id domain.RunnerID) ([]domain.Task, error) {
	var on []domain.Task
	for _, t := range s.mem.Tasks() {
		if t.Runner == id && t.State.Live() && t.State != domain.Queued {
			on = append(on, t)
		}
	}
	return on, nil
}

func (s readStore) TasksToType(ctx context.Context, id domain.RunnerID, _ time.Time, _ int) ([]domain.Task, error) {
	return s.TasksOn(ctx, id)
}

func (readStore) NoteRoom(context.Context, domain.RunnerID, int64, *domain.Room) (bool, error) {
	return true, nil
}

func (s readStore) Machines(ctx context.Context) ([]domain.Machine, error) {
	on, _ := s.TasksOn(ctx, "r1")
	return []domain.Machine{{ID: "r1", Running: len(on)}}, nil
}

// fakeLink is the runner's end of a link: it lists the tasks it holds and records the ops sent to it.
type fakeLink struct {
	mu     sync.Mutex
	held   []string
	parts  map[string][]wire.ListedPart
	ops    []wire.Kind
	rels   []string
	stops  []string
	starts []wire.TaskStart
	sends  []wire.TermSend
	// typedAtOnce answers term.send as a runner that typed the line straight in; otherwise it holds the line it knows.
	typedAtOnce bool
	// flip makes box.stop and box.start set the listed Box state, and boxErr, when set, answers both.
	flip     bool
	boxErr   *wire.Error
	startErr *wire.Error
	// boxStarts are the box.start bodies sent, in order, and setupFailed what each box.start answers in SetupFailed.
	boxStarts   []wire.BoxStart
	setupFailed string
	// sleepErr answers box.sleep, after a pause when sleepPaused; inSleep runs while box.sleep is under way, outside mu.
	sleepErr    *wire.Error
	sleepPaused bool
	inSleep     func()
	// mem is the memory and cpu the free processors the runner reports, nil for not known, and reportErr, when set, answers runner.report.
	mem       uint64
	cpu       *float64
	swap      *uint64
	reportErr *wire.Error
	// desk, when set, answers session.scan and session.upload, outside mu, as a save runs beside the tick.
	desk *sessionDesk
	// done, when set, is closed when the link ends.
	done chan struct{}
}

func (l *fakeLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	l.mu.Lock()
	l.ops = append(l.ops, op)
	if op == wire.KindSessionScan || op == wire.KindSessionUpload {
		l.mu.Unlock()
		return l.desk.serve(ctx, op, body, out)
	}
	if op == wire.KindBoxSleep {
		l.mu.Unlock()
		return l.sleep(body, out)
	}
	defer l.mu.Unlock()
	if op == wire.KindTaskList {
		l.list(out.(*wire.TaskListReply))
	}
	l.record(body)
	if s, ok := body.(wire.TaskStart); ok {
		l.starts = append(l.starts, s)
		if l.startErr != nil {
			return nil, l.startErr
		}
	}
	if op == wire.KindBoxStop || op == wire.KindBoxStart {
		return l.box(op, body, out)
	}
	return l.answer(op, out)
}

func (l *fakeLink) list(reply *wire.TaskListReply) {
	for _, id := range l.held {
		reply.Tasks = append(reply.Tasks, wire.ListedTask{Fence: wire.Fence{Task: id, Run: 1}, Parts: slices.Clone(l.parts[id])})
	}
}

func (l *fakeLink) answer(op wire.Kind, out any) (Stream, error) {
	if op == wire.KindRunnerReport {
		return l.report(out)
	}
	l.termReply(out)
	return nopStream{}, nil
}

// termReply answers a term.send as the runner would: holding the line it knows, unless it types it at once.
func (l *fakeLink) termReply(out any) {
	if r, ok := out.(*wire.TermSendReply); ok && !l.typedAtOnce {
		r.Held, r.Waits = true, domain.HeldStart
	}
}

func (l *fakeLink) record(body any) {
	switch b := body.(type) {
	case wire.TaskRelease:
		l.rels = append(l.rels, b.Task)
	case wire.TermSend:
		l.sends = append(l.sends, b)
	case wire.BoxStop:
		l.stops = append(l.stops, b.Task)
	case wire.BoxStart:
		l.boxStarts = append(l.boxStarts, b)
	}
}

func (l *fakeLink) report(out any) (Stream, error) {
	if l.reportErr != nil {
		return nil, l.reportErr
	}
	out.(*wire.RunnerReportReply).MemAvailable = l.mem
	out.(*wire.RunnerReportReply).CPUFree = l.cpu
	out.(*wire.RunnerReportReply).SwapFree = l.swap
	return nopStream{}, nil
}

func (l *fakeLink) box(op wire.Kind, body, out any) (Stream, error) {
	if l.boxErr != nil {
		return nil, l.boxErr
	}
	task, want := "", "exited"
	switch b := body.(type) {
	case wire.BoxStop:
		task = b.Task
	case wire.BoxStart:
		task, want = b.Task, "running"
		r := out.(*wire.BoxStartReply)
		r.SetupFailed, r.Started = l.setupFailed, b.In != nil
	}
	for i, p := range l.parts[task] {
		if p.Name == "box" && p.State != want && l.flip {
			woke := p.State == "paused"
			l.parts[task][i].State = want
			if r, ok := out.(*wire.BoxStartReply); ok && op == wire.KindBoxStart {
				r.Started, r.Woke = !woke, woke
			}
		}
	}
	return nopStream{}, nil
}

func (l *fakeLink) Done() <-chan struct{} { return l.done }
func (*fakeLink) Close() error            { return nil }

func (l *fakeLink) count(op wire.Kind) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, o := range l.ops {
		if o == op {
			n++
		}
	}
	return n
}

type nopStream struct{}

func (nopStream) Recv(any) error              { return io.EOF }
func (nopStream) Read([]byte) (int, error)    { return 0, io.EOF }
func (nopStream) Write(p []byte) (int, error) { return len(p), nil }
func (nopStream) Close() error                { return nil }

// keepRig is a portal replica's view of one machine that holds one task.
type keepRig struct {
	t     *testing.T
	mem   *tasktest.Memory
	clock *tasktest.Clock
	svc   *task.Service
	link  *fakeLink
	h     *holding
	rv    *revivesDone
}

func newKeepRig(t *testing.T) *keepRig {
	t.Helper()
	mem := tasktest.NewMemory()
	clock := tasktest.NewClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	svc := task.New(mem, clock, task.Config{TimeLimit: limit, KeepWindow: window})
	l := &fakeLink{mem: 16 << 30}
	c := NewControl(ControlConfig{Store: readStore{mem: mem}, Tasks: svc, Clock: clock, Log: slog.New(slog.DiscardHandler)})
	return &keepRig{t: t, mem: mem, clock: clock, svc: svc, link: l, h: &holding{c: c, id: "r1", link: l, log: c.cfg.Log, starting: map[domain.TaskID]bool{}}}
}

// taskOn starts a person's task, runs it on r1 and leaves the runner holding its containers.
func (k *keepRig) taskOn(id domain.TaskID) {
	k.t.Helper()
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		k.t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := k.svc.Report(ctx, id, r); err != nil {
			k.t.Fatal(err)
		}
	}
	k.link.held = append(k.link.held, string(id))
}

// reconcile waits for what the pass started beside it, such as a sleep, so the test's next step and the fake clock follow it.
func (k *keepRig) reconcile() {
	k.t.Helper()
	if err := k.h.reconcile(context.Background()); err != nil {
		k.t.Fatal(err)
	}
	k.h.wg.Wait()
}

func (k *keepRig) expire() {
	k.t.Helper()
	if err := k.h.c.expire(context.Background()); err != nil {
		k.t.Fatal(err)
	}
}

func (k *keepRig) load(id domain.TaskID) domain.Task {
	k.t.Helper()
	got, err := k.mem.Load(context.Background(), id)
	if err != nil {
		k.t.Fatal(err)
	}
	return got
}

func (k *keepRig) rows(id domain.TaskID) int {
	n := 0
	for _, r := range k.mem.Events(id) {
		if r.Kind == domain.KindNote && string(r.Data) == `{"text":"containers released: keep window ended"}` {
			n++
		}
	}
	return n
}

func (k *keepRig) end(id domain.TaskID) {
	k.t.Helper()
	if _, err := k.svc.End(context.Background(), id); err != nil {
		k.t.Fatal(err)
	}
}

func TestADoneTaskKeepsItsContainersForTheWindowThenTheyAreReleasedOnceWithAnEvent(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	k.end("t1")
	k.clock.Advance(window - time.Second)
	k.reconcile()
	if len(k.link.rels) != 0 || k.rows("t1") != 0 {
		t.Fatalf("inside the window: released %v, %d release rows", k.link.rels, k.rows("t1"))
	}
	k.clock.Advance(time.Second)
	k.reconcile()
	k.reconcile()
	if len(k.link.rels) != 2 || k.link.rels[0] != "t1" || k.rows("t1") != 1 {
		t.Fatalf("after the window: released %v (the runner still lists it, so the release repeats), %d release rows, want one", k.link.rels, k.rows("t1"))
	}
	if k.link.count(wire.KindTaskStop) != 0 {
		t.Error("a task past its window was stopped, not released")
	}
}

func TestAReopenInsideTheWindowRestartsTheClockForTheReleaseToo(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	k.end("t1")
	k.clock.Advance(window / 2)
	k.reopen("t1")
	k.clock.Advance(window)
	k.reconcile()
	if len(k.link.rels) != 0 {
		t.Fatalf("a reopened, running task was released: %v", k.link.rels)
	}
	k.end("t1")
	k.clock.Advance(window - time.Second)
	k.reconcile()
	if len(k.link.rels) != 0 {
		t.Fatalf("the new window was cut short: %v", k.link.rels)
	}
	k.clock.Advance(time.Second)
	k.reconcile()
	if len(k.link.rels) != 1 || k.rows("t1") != 1 {
		t.Fatalf("released %v with %d rows after the new window", k.link.rels, k.rows("t1"))
	}
}

func TestAFailedTaskIsKeptForTheWindowToo(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	if _, err := k.svc.MachineRevoked(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(window - time.Second)
	k.reconcile()
	k.clock.Advance(time.Second)
	k.reconcile()
	if len(k.link.rels) != 1 || k.rows("t1") != 1 {
		t.Fatalf("released %v with %d rows", k.link.rels, k.rows("t1"))
	}
}

func TestARunningTaskFailsAtItsTimeLimitAndKeepsItsContainersForTheWindow(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	k.clock.Advance(limit - time.Second)
	k.expire()
	if got, _ := k.mem.Load(context.Background(), "t1"); got.State != domain.Running {
		t.Fatalf("before the limit the task is %s", got.State)
	}
	k.clock.Advance(time.Second)
	k.expire()
	k.reconcile()
	got, _ := k.mem.Load(context.Background(), "t1")
	if got.State != domain.Failed || got.Failure != "time limit reached" {
		t.Fatalf("at the limit the task is %s with %q", got.State, got.Failure)
	}
	if k.link.count(wire.KindTaskStop) != 0 || len(k.link.rels) != 0 {
		t.Fatal("a task that failed at its limit lost its containers inside the keep window")
	}
	k.clock.Advance(window)
	k.reconcile()
	if len(k.link.rels) != 1 {
		t.Fatalf("released %v after the window", k.link.rels)
	}
}

func TestACancelledTaskAndATaskThePortalDoesNotKnowAreStoppedAtOnce(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	if _, err := k.svc.Cancel(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	k.link.held = append(k.link.held, "stray")
	k.reconcile()
	if k.link.count(wire.KindTaskStop) != 2 || len(k.link.rels) != 0 {
		t.Fatalf("stops %d, releases %v, want both tasks stopped", k.link.count(wire.KindTaskStop), k.link.rels)
	}
}

func TestAFreePromptIdleAfterACleanTurnEndIsDoneAtTheSweep(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	if _, err := k.svc.Report(context.Background(), "t1", task.Report{Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 1}); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(domain.IdleDone - time.Second)
	k.expire()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("before the idle time the task is %s", got.State)
	}
	k.clock.Advance(time.Second)
	k.expire()
	if got := k.load("t1"); got.State != domain.Done {
		t.Fatalf("at the idle time the task is %s", got.State)
	}
}

func TestATaskWhoseMachineNeverReturnsFailsAtItsTimeLimit(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	k.clock.Advance(limit)
	k.expire()
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != "time limit reached" {
		t.Fatalf("with no link to its host, past the limit the task is %s with %q", got.State, got.Failure)
	}
	if len(k.link.ops) != 0 {
		t.Errorf("the time limit sent %v to the host", k.link.ops)
	}
}

func running5(box wire.ListedPart) []wire.ListedPart {
	parts := []wire.ListedPart{box}
	for _, p := range []string{"boxproxy", "desk", "deskproxy", "relay"} {
		parts = append(parts, wire.ListedPart{Name: p, State: "running"})
	}
	return parts
}

func TestARunningTaskWhoseDeskExitedFailsWithTheExitCodeAndKeepsItsContainers(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	parts := running5(wire.ListedPart{Name: "box", State: "running"})
	parts[2] = wire.ListedPart{Name: "desk", State: "exited", ExitCode: 137}
	k.link.parts = map[string][]wire.ListedPart{"t1": parts}
	k.reconcile()
	k.reconcile()
	got := k.load("t1")
	if got.State != domain.Failed || got.Failure != "the desk container exited with code 137" {
		t.Fatalf("the task is %s with %q", got.State, got.Failure)
	}
	if k.link.count(wire.KindTaskStop) != 0 || len(k.link.rels) != 0 {
		t.Error("a task whose Box exited lost its other containers inside the keep window")
	}
}

func TestAWaitingTaskWhoseDeskExitedFails(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	if _, err := k.svc.Asked(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	parts := running5(wire.ListedPart{Name: "box", State: "running"})
	parts[2] = wire.ListedPart{Name: "desk", State: "exited", ExitCode: 137}
	k.link.parts = map[string][]wire.ListedPart{"t1": parts}
	k.reconcile()
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != "the desk container exited with code 137" {
		t.Fatalf("the task is %s with %q", got.State, got.Failure)
	}
}

func TestARunningTaskNamesEachMissingContainerAndATaskWithNoneIsGone(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	k.taskOn("t2")
	parts := running5(wire.ListedPart{Name: "box", State: "running"})
	parts[2] = wire.ListedPart{Name: "desk", State: wire.PartMissing}
	k.link.parts = map[string][]wire.ListedPart{"t1": parts}
	k.link.held = []string{"t1"}
	k.reconcile()
	if got := k.load("t1"); got.Failure != "the desk container is gone" {
		t.Errorf("t1 is %s with %q", got.State, got.Failure)
	}
	if got := k.load("t2"); got.State != domain.Failed || got.Failure != "the task's containers are gone from its host" {
		t.Errorf("t2, which the runner does not list, is %s with %q", got.State, got.Failure)
	}
}

func TestARunningTaskStaysRunningWhileItsContainersRunOrTheRunnerListsNoParts(t *testing.T) {
	k := newKeepRig(t)
	k.taskOn("t1")
	k.taskOn("t2")
	k.link.parts = map[string][]wire.ListedPart{"t1": running5(wire.ListedPart{Name: "box", State: "running"})}
	k.reconcile()
	for _, id := range []domain.TaskID{"t1", "t2"} {
		if got := k.load(id); got.State != domain.Running {
			t.Errorf("%s is %s with %q", id, got.State, got.Failure)
		}
	}
}
