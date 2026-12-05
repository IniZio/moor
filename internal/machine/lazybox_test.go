package machine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// boxLink is a runner that serves lazy Boxes: it records each box.start and answers with reply or err, after gate
// opens when one is set.
type boxLink struct {
	*fakeLink
	mu     sync.Mutex
	starts []wire.BoxStart
	reply  wire.BoxStartReply
	err    error
	gate   chan struct{}
}

func (l *boxLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindBoxStart {
		return l.fakeLink.Open(ctx, op, body, out)
	}
	l.mu.Lock()
	l.starts = append(l.starts, body.(wire.BoxStart))
	gate := l.gate
	l.mu.Unlock()
	if gate != nil {
		<-gate
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return nil, l.err
	}
	*out.(*wire.BoxStartReply) = l.reply
	l.reply.Started = false
	return nopStream{}, nil
}

func (l *boxLink) sent() []wire.BoxStart {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]wire.BoxStart(nil), l.starts...)
}

var lazyImages = wire.Images{Box: "registry.example.org/box:9", Desk: "registry.example.org/desk:9"}

// lazyRig holds the link of a lazy-Box runner, with a setup line, warm state, Box variables and images to give.
func lazyRig(t *testing.T) (*keepRig, *boxLink) {
	t.Helper()
	k := newKeepRig(t)
	l := &boxLink{fakeLink: k.link, reply: wire.BoxStartReply{Started: true, Created: true}}
	k.h.link, k.h.proto = l, wire.ProtoLazyBox
	ready := domain.WarmRow{Key: "3f9a2c77", Phase: domain.WarmReady, Image: "moor-warm:3f", Volume: "moor-warm-3f", Branch: "main", Commit: "8d1e04f9", BuiltAt: time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)}
	cfg := &k.h.c.cfg
	cfg.Access = func(domain.Task) wire.ProxyAccess {
		return wire.ProxyAccess{Portal: "https://portal.example.com", BoxToken: "box.a"}
	}
	cfg.Setup = func(context.Context, domain.Task) (string, error) { return "make setup", nil }
	cfg.Warm = &pickWarm{pick: domain.WarmPick{Use: &ready}}
	cfg.BoxEnv = func(context.Context, domain.Task) []wire.EnvVar { return []wire.EnvVar{{Name: "CI", Value: "1"}} }
	cfg.Images = lazyImages
	t.Cleanup(k.h.c.hold(k.h))
	return k, l
}

func (s readStore) EventsAfter(_ context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error) {
	var out []domain.EventRow
	for _, r := range s.mem.Events(id) {
		if r.Seq > after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (k *keepRig) boxStates(id domain.TaskID) []string {
	var out []string
	for _, r := range k.mem.Events(id) {
		var d domain.BoxData
		if r.Kind == domain.KindBox && json.Unmarshal(r.Data, &d) == nil {
			out = append(out, string(d.State)+":"+d.Detail)
		}
	}
	return out
}

func (k *keepRig) notes(id domain.TaskID, phase string) int {
	n := 0
	for _, r := range k.mem.Events(id) {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil {
			if p, _ := domain.NotePhase(d.Text); p == phase {
				n++
			}
		}
	}
	return n
}

func (k *keepRig) ensure(id domain.TaskID) BoxOutcome {
	k.t.Helper()
	out, err := k.h.c.EnsureBox(context.Background(), id, domain.MainBox, false, "")
	if err != nil {
		k.t.Fatal(err)
	}
	return out
}

func TestAStartToALazyRunnerCarriesNoBoxWorkAndReadsNoSetupLine(t *testing.T) {
	k, _ := lazyRig(t)
	read := 0
	k.h.c.cfg.Setup = func(context.Context, domain.Task) (string, error) {
		read++
		return "", &RefusedStart{Reason: "the setup file is refused"}
	}
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "where is the total computed?", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts sent, want 1", len(k.link.starts))
	}
	s := k.link.starts[0]
	if !s.LazyBox || s.Setup != "" || s.Warm != nil || s.BoxEnv != nil || s.Images == nil || *s.Images != lazyImages {
		t.Fatalf("the start is %+v, want a lazy one with the images and no Box work", s)
	}
	if read != 0 || k.notes("t1", domain.PhaseWarm) != 0 || len(k.boxStates("t1")) != 0 {
		t.Fatalf("the start read the setup line %d times, wrote %d warm notes and Box rows %q", read, k.notes("t1", domain.PhaseWarm), k.boxStates("t1"))
	}
	if got := k.load("t1").State; got != domain.Running {
		t.Fatalf("the task is %s, want running with no Box", got)
	}
}

func TestTheFirstCommandStartsTheBoxFromItsSpecAndALaterOneFindsItRunning(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	if got := k.ensure("t1"); got.Result != BoxStartedNow || got.Restarted {
		t.Fatalf("the first command got %+v, want a Box started for the first time", got)
	}
	starts := l.sent()
	if len(starts) != 1 || starts[0].Spec == nil {
		t.Fatalf("box.start sent %+v, want one with a spec", starts)
	}
	if !fullSpec(starts[0]) {
		t.Fatalf("the start is %+v with spec %+v", starts[0].Fence, *starts[0].Spec)
	}
	if got := k.ensure("t1"); got.Result != BoxWasRunning {
		t.Fatalf("a later command got %+v, want the Box already running", got)
	}
	if starts := l.sent(); len(starts) != 2 || starts[1].Spec != nil {
		t.Fatalf("the later box.start is %+v, want one with no spec, as the Box exists", starts)
	}
	if got := k.boxStates("t1"); len(got) != 2 || got[0] != "starting:" || got[1] != "ready:" {
		t.Fatalf("Box rows %q, want starting then ready once", got)
	}
}

func TestTheBoxStartsFirstRowComesBeforeItsWarmNote(t *testing.T) {
	k, _ := lazyRig(t)
	k.taskOn("t1")
	k.ensure("t1")
	if n := k.notes("t1", domain.PhaseWarm); n != 1 {
		t.Fatalf("%d warm notes, want the one of the Box start", n)
	}
	rows := k.mem.Events("t1")
	if i := slices.IndexFunc(rows, func(r domain.EventRow) bool { return r.Kind == domain.KindNote || r.Kind == domain.KindBox }); rows[i].Kind != domain.KindBox {
		t.Fatal("a note came before the Box's first row, so the run page would show it under Set up")
	}
}

func fullSpec(s wire.BoxStart) bool {
	spec := s.Spec
	return s.Task == "t1" && s.Run == 1 && spec.Setup == "make setup" && spec.Warm != nil && spec.Warm.Image == "moor-warm:3f" &&
		spec.Repo.Path == "acme/app" && spec.Proxies.BoxToken == "box.a" && len(spec.BoxEnv) == 1 && spec.Images != nil && *spec.Images == lazyImages
}

func TestTwoRacingFirstCommandsStartOneBox(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.gate = make(chan struct{})
	outs := make(chan BoxOutcome, 2)
	for range 2 {
		go func() {
			out, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, "")
			if err != nil {
				t.Error(err)
			}
			outs <- out
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(l.gate)
	for range 2 {
		if got := <-outs; got.Result != BoxStartedNow {
			t.Errorf("a racing command got %+v, want the Box the first start made", got)
		}
	}
	if n := len(l.sent()); n != 1 {
		t.Fatalf("box.start sent %d times, want once", n)
	}
	if got := k.boxStates("t1"); len(got) != 2 {
		t.Fatalf("Box rows %q, want one start", got)
	}
}

func TestACommandThatGivesUpLeavesTheStartToFinishAndRecordIt(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.gate = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, "")
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("a command that gave up got %v", err)
	}
	close(l.gate)
	k.h.wg.Wait()
	if got := k.boxStates("t1"); len(got) != 2 || got[1] != "ready:" {
		t.Fatalf("Box rows %q, want the start the runner finished recorded", got)
	}
}

func TestAFailedBoxStartGivesTheReasonAndTheNextCommandTriesAgain(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.err = &wire.Error{Code: wire.CodeInternal, Msg: "pull registry.example.org/box:9: not found"}
	got := k.ensure("t1")
	if got.Result != BoxStartFailed || got.Reason != "pull registry.example.org/box:9: not found" {
		t.Fatalf("the command got %+v, want the failure with its reason", got)
	}
	if rows := k.boxStates("t1"); len(rows) != 2 || rows[1] != "failed:pull registry.example.org/box:9: not found" {
		t.Fatalf("Box rows %q", rows)
	}
	if st := k.load("t1").State; st != domain.Running {
		t.Fatalf("a failed Box start left the task %s, want running", st)
	}
	l.err = nil
	if got := k.ensure("t1"); got.Result != BoxStartedNow {
		t.Fatalf("the next command got %+v", got)
	}
	if starts := l.sent(); len(starts) != 2 || starts[1].Spec == nil {
		t.Fatalf("the next start is %+v, want one from the spec again", starts)
	}
}

func TestASetupLineTheSettingsRefuseFailsTheBoxStartAndNotTheTask(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	k.h.c.cfg.Setup = func(context.Context, domain.Task) (string, error) {
		return "", &RefusedStart{Reason: "example-org/skills is not in the settings' allowed repositories."}
	}
	if got := k.ensure("t1"); got.Result != BoxStartFailed || got.Reason != "example-org/skills is not in the settings' allowed repositories." {
		t.Fatalf("the command got %+v", got)
	}
	if n := len(l.sent()); n != 0 {
		t.Fatalf("box.start sent %d times, want none", n)
	}
	if st := k.load("t1").State; st != domain.Running {
		t.Fatalf("the task is %s", st)
	}
}

func TestASetupLineThatCannotBeReadYetIsAnErrorAndNoStart(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	k.h.c.cfg.Setup = func(context.Context, domain.Task) (string, error) { return "", errors.New("home not fetched") }
	if _, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, ""); err == nil {
		t.Fatal("no error")
	}
	if n := len(l.sent()); n != 0 || len(k.boxStates("t1")) != 0 {
		t.Fatalf("box.start sent %d times, rows %q", n, k.boxStates("t1"))
	}
}

func TestAFailedSetupLineReachesTheCommandAndTheBoxStaysUp(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.reply.SetupFailed = "make: *** [setup] Error 1"
	got := k.ensure("t1")
	if got.Result != BoxStartedNow || got.SetupFailed != "make: *** [setup] Error 1" {
		t.Fatalf("the command got %+v", got)
	}
	if rows := k.boxStates("t1"); len(rows) != 2 || rows[1] != "ready:" {
		t.Fatalf("Box rows %q", rows)
	}
}

func TestOnlyARunningTaskStartsABox(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	k.end("t1")
	if _, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, ""); !errors.Is(err, domain.ErrNoSession) {
		t.Fatalf("a done task: %v", err)
	}
	if n := len(l.sent()); n != 0 {
		t.Fatalf("box.start sent %d times", n)
	}
}

func TestAWaitingTaskStartsABox(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	if _, err := k.svc.Asked(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	if got := k.ensure("t1"); got.Result != BoxStartedNow || len(l.sent()) != 1 {
		t.Fatalf("the command got %+v, box.start sent %d times", got, len(l.sent()))
	}
}

func TestASteerLeavesTheStoppedBoxAndTheNextCommandRestartsIt(t *testing.T) {
	k, l := lazyRig(t)
	k.link.parts = map[string][]wire.ListedPart{"t1": {{Name: "boxproxy", State: "running"}, {Name: "desk", State: "running"}}}
	k.link.flip = true
	k.taskOn("t1")
	if got := k.ensure("t1"); got.Result != BoxStartedNow {
		t.Fatalf("first start %+v", got)
	}
	k.link.parts["t1"] = append(k.link.parts["t1"], wire.ListedPart{Name: "box", State: "running"})
	k.end("t1")
	k.reconcile()
	if rows := k.boxStates("t1"); rows[len(rows)-1] != "stopped:" {
		t.Fatalf("Box rows %q, want stopped last", rows)
	}
	k.reopen("t1")
	k.reconcile()
	if st := k.load("t1").State; st != domain.Running || len(l.sent()) != 1 {
		t.Fatalf("after the steer the task is %s with %d Box starts, want running with its Box still stopped", st, len(l.sent()))
	}
	l.reply.Started = true
	got := k.ensure("t1")
	if got.Result != BoxStartedNow || !got.Restarted {
		t.Fatalf("the next command got %+v, want the Box restarted", got)
	}
	if starts := l.sent(); starts[len(starts)-1].Spec != nil {
		t.Fatal("a stopped Box was sent a spec")
	}
}

func TestARunningTaskWithNoBoxIsNotLost(t *testing.T) {
	k, _ := lazyRig(t)
	k.link.parts = map[string][]wire.ListedPart{"t1": {{Name: "boxproxy", State: "running"}, {Name: "box", State: wire.PartMissing}, {Name: "desk", State: "running"}}}
	k.taskOn("t1")
	k.reconcile()
	if st := k.load("t1").State; st != domain.Running {
		t.Fatalf("a task with no Box yet is %s", st)
	}
}

func TestARunnerBeforeLazyBoxesStartsTheBoxWithTheTaskAndACommandFindsItRunning(t *testing.T) {
	k, l := lazyRig(t)
	k.h.proto = wire.ProtoBox
	l.reply = wire.BoxStartReply{}
	k.taskOn("t1")
	if got := k.ensure("t1"); got.Result != BoxWasRunning {
		t.Fatalf("got %+v", got)
	}
	if starts := l.sent(); len(starts) != 1 || starts[0].Spec != nil {
		t.Fatalf("an older runner was sent %+v, which it would refuse", starts)
	}
	if rows := k.boxStates("t1"); len(rows) != 0 {
		t.Fatalf("Box rows %q, want none for a Box the task started with", rows)
	}
}

func TestASetupFailureIsToldOnTheStartThatRanItAndNotOnARestart(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.reply = wire.BoxStartReply{Started: true, Created: true, SetupFailed: "make: *** [setup] Error 1"}
	if got := k.ensure("t1"); got.SetupFailed == "" {
		t.Fatalf("the first start told %+v, want the setup failure", got)
	}
	l.reply = wire.BoxStartReply{Started: true, SetupFailed: "make: *** [setup] Error 1"}
	if got := k.ensure("t1"); got.SetupFailed != "" || !got.Restarted {
		t.Fatalf("a restart of the Box told %+v, want only that it restarted", got)
	}
}

func TestAStartToARunnerBeforeLazyBoxesCarriesTheBoxWorkInTheShapeItReads(t *testing.T) {
	k, _ := lazyRig(t)
	k.h.proto = wire.ProtoBox
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "run the tests", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts sent, want 1", len(k.link.starts))
	}
	s := k.link.starts[0]
	if s.LazyBox || s.Setup != "make setup" || s.Warm == nil || len(s.BoxEnv) != 1 {
		t.Fatalf("the start is %+v, want the Box's setup, warm state and variables", s)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "lazy_box") {
		t.Fatalf("an older runner would be sent %s, %v", b, err)
	}
}
