package machine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

type namedLink struct {
	*boxLink
	stopMu sync.Mutex
	stops  []wire.BoxStop
}

func (l *namedLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if s, ok := body.(wire.BoxStop); ok {
		l.stopMu.Lock()
		l.stops = append(l.stops, s)
		l.stopMu.Unlock()
	}
	return l.boxLink.Open(ctx, op, body, out)
}

func namedRig(t *testing.T) (*keepRig, *namedLink) {
	t.Helper()
	k, b := lazyRig(t)
	l := &namedLink{boxLink: b}
	k.h.link, k.h.proto, k.h.slots = l, wire.ProtoNamedBox, 8
	k.link.parts = map[string][]wire.ListedPart{}
	k.taskOn("t1")
	return k, l
}

func (k *keepRig) ensureNamed(name domain.BoxName, fresh bool) BoxOutcome {
	k.t.Helper()
	out, err := k.h.c.EnsureBox(context.Background(), "t1", name, fresh, "")
	if err != nil {
		k.t.Fatal(err)
	}
	return out
}

func (k *keepRig) namedRows() []string {
	var out []string
	for _, r := range k.mem.Events("t1") {
		var d domain.BoxData
		if r.Kind == domain.KindBox && json.Unmarshal(r.Data, &d) == nil {
			out = append(out, d.Name+":"+string(d.State)+":"+d.Detail)
		}
	}
	return out
}

func sentNames(starts []wire.BoxStart) []string {
	var out []string
	for _, s := range starts {
		out = append(out, s.Name)
	}
	return out
}

func TestANamedBoxStartsFromItsSpecUnderItsNameAndSaysWhereToReachIt(t *testing.T) {
	k, l := namedRig(t)
	out := k.ensureNamed("web", false)
	if out.Result != BoxStartedNow || out.Reach != "rootless@web" || out.Tree != "/workspace" {
		t.Fatalf("got %+v, want web started, reached as rootless@web in /workspace", out)
	}
	starts := l.sent()
	if len(starts) != 1 || starts[0].Name != "web" || starts[0].Spec == nil || !fullSpec(starts[0]) {
		t.Fatalf("box.start sent %+v, want one for web with the task's spec", starts)
	}
	if got := strings.Join(k.namedRows(), "|"); got != "web:starting:|web:ready:" {
		t.Fatalf("Box rows %q, want web's start under its name", got)
	}
	if out := k.ensureNamed(domain.MainBox, false); out.Reach != "rootless@main" {
		t.Fatalf("main answered %+v", out)
	}
	if starts := l.sent(); starts[1].Name != "" || starts[1].Spec == nil {
		t.Fatalf("main's start %+v, want no name, as a peer before named Boxes reads it, and a spec of its own", starts[1])
	}
}

func TestAFifthBoxIsRefusedWithNoRowEvenWithOneStopped(t *testing.T) {
	k, l := namedRig(t)
	for _, n := range []domain.BoxName{domain.MainBox, "api", "web", "db"} {
		k.ensureNamed(n, false)
	}
	if err := k.h.c.StopBox(context.Background(), "t1", "db"); err != nil {
		t.Fatal(err)
	}
	rows := len(k.namedRows())
	out := k.ensureNamed("cache", false)
	if out.Result != BoxStartFailed || !strings.Contains(out.Reason, "this task already has 4 Boxes") {
		t.Fatalf("the fifth Box got %+v, want it refused at the limit", out)
	}
	if slices.Contains(sentNames(l.sent()), "cache") || len(k.namedRows()) != rows {
		t.Fatalf("the refused Box was sent %q or wrote rows %q", sentNames(l.sent()), k.namedRows())
	}
	if out := k.ensureNamed("db", false); out.Result == BoxStartFailed {
		t.Fatalf("the stopped fourth Box did not start again: %+v", out)
	}
}

func TestTwoNewBoxesRacingForTheLastPlaceGetOne(t *testing.T) {
	k, l := namedRig(t)
	for _, n := range []domain.BoxName{domain.MainBox, "api", "web"} {
		k.ensureNamed(n, false)
	}
	l.gate = make(chan struct{})
	outs := make(chan BoxOutcome, 2)
	for _, n := range []domain.BoxName{"db", "cache"} {
		go func() {
			out, err := k.h.c.EnsureBox(context.Background(), "t1", n, false, "")
			if err != nil {
				t.Error(err)
			}
			outs <- out
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(l.gate)
	refused := 0
	for range 2 {
		if out := <-outs; out.Result == BoxStartFailed {
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("%d of two racing new Boxes refused, want one; rows %q", refused, k.namedRows())
	}
}

func TestANamedBoxOnARunnerBeforeNamedBoxesIsRefusedAndNothingIsSent(t *testing.T) {
	k, l := namedRig(t)
	k.h.proto = wire.ProtoLazyBox
	for _, ask := range []struct {
		name  domain.BoxName
		fresh bool
	}{{"web", false}, {domain.MainBox, true}} {
		if out := k.ensureNamed(ask.name, ask.fresh); out.Result != BoxStartFailed || out.Reason == "" {
			t.Fatalf("%+v got %+v, want a refusal that says why", ask, out)
		}
	}
	if n := len(l.sent()); n != 0 || len(k.namedRows()) != 0 {
		t.Fatalf("box.start sent %d times, rows %q", n, k.namedRows())
	}
}

func TestAFreshBoxSkipsTheWarmStateAndTheSetupLine(t *testing.T) {
	k, l := namedRig(t)
	read := 0
	k.h.c.cfg.Setup = func(context.Context, domain.Task) (string, error) {
		read++
		return "make setup", nil
	}
	k.ensureNamed("scratch", true)
	s := l.sent()[0]
	if !s.Fresh || s.Spec == nil || s.Spec.Setup != "" || s.Spec.Warm != nil || s.Spec.Repo.Path != "acme/app" {
		t.Fatalf("the fresh start is %+v with spec %+v", s, s.Spec)
	}
	if read != 0 || k.notes("t1", domain.PhaseWarm) != 0 {
		t.Fatalf("a fresh start read the setup line %d times and wrote %d warm notes", read, k.notes("t1", domain.PhaseWarm))
	}
}

func TestADoneTaskStopsEveryBoxWithOneStopAndARowPerRunningName(t *testing.T) {
	k, l := namedRig(t)
	for _, n := range []domain.BoxName{domain.MainBox, "web", "api"} {
		k.ensureNamed(n, false)
	}
	k.link.parts["t1"] = []wire.ListedPart{
		{Name: "desk", State: "running"}, {Name: "box", State: "running"}, {Name: "box-web", State: "running"}, {Name: "box-api", State: "exited"},
	}
	k.end("t1")
	k.reconcile()
	if len(l.stops) != 1 || l.stops[0].Name != "" {
		t.Fatalf("box.stop sent %+v, want one with no name, for every Box", l.stops)
	}
	rows := k.namedRows()
	if got := strings.Join(rows[len(rows)-2:], "|"); got != ":stopped:|web:stopped:" {
		t.Fatalf("Box rows %q, want main and web stopped", rows)
	}
	if n := strings.Count(strings.Join(rows, "|"), "api:stopped"); n != 0 {
		t.Fatalf("api, which was not running, got %d stopped rows", n)
	}
}

func TestStoppingOneBoxLeavesTheOthersAlone(t *testing.T) {
	k, l := namedRig(t)
	k.ensureNamed("api", false)
	k.ensureNamed("web", false)
	ctx := context.Background()
	if err := k.h.c.StopBox(ctx, "t1", "api"); err != nil {
		t.Fatal(err)
	}
	if len(l.stops) != 1 || l.stops[0].Name != "api" {
		t.Fatalf("box.stop sent %+v, want one naming api", l.stops)
	}
	boxes, err := k.h.c.BoxesOf(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.NamedBox{{Name: "api", State: domain.BoxStopped}, {Name: "web", State: domain.BoxReady}}
	if !slices.Equal(boxes, want) {
		t.Fatalf("Boxes %+v, want %+v", boxes, want)
	}
	if err := k.h.c.StopBox(ctx, "t1", "nope"); !errors.Is(err, domain.ErrBadBoxName) {
		t.Fatalf("stopping a Box the task never made: %v", err)
	}
	if err := k.h.c.StopBox(ctx, "t1", "api"); err != nil || len(l.stops) != 1 {
		t.Fatalf("stopping a stopped Box: %v, %d stops", err, len(l.stops))
	}
	k.ensureNamed(domain.MainBox, false)
	if err := k.h.c.StopBox(ctx, "t1", domain.MainBox); err != nil || l.stops[1].Name != "main" {
		t.Fatalf("stopping main: %v, %+v; want a stop that names main alone", err, l.stops)
	}
}

func TestPlacementCountsEachRunningNamedBoxAsASlot(t *testing.T) {
	k := newKeepRig(t)
	k.h.slots = 2
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.link.parts = map[string][]wire.ListedPart{}
	k.taskOn("t1")
	k.link.parts["t1"] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box", State: "running"}, {Name: "box-web", State: "running"}}
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t2", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	if err := k.h.place(ctx); err != nil {
		t.Fatal(err)
	}
	k.h.wg.Wait()
	if st := k.load("t2").State; st != domain.Queued {
		t.Fatalf("t2 is %s, want it waiting: t1 and its Box web hold both slots", st)
	}
	k.link.parts["t1"][2].State = "exited"
	k.reconcile()
	if err := k.h.place(ctx); err != nil {
		t.Fatal(err)
	}
	k.h.wg.Wait()
	if st := k.load("t2").State; st == domain.Queued {
		t.Fatal("t2 still waits after Box web stopped")
	}
}

func TestAStoppedNamedBoxDoesNotLoseItsTask(t *testing.T) {
	k, _ := namedRig(t)
	k.link.parts["t1"] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box-web", State: "exited", ExitCode: 137}}
	k.reconcile()
	if st := k.load("t1").State; st != domain.Running {
		t.Fatalf("a task whose Box web stopped is %s", st)
	}
}

// keptRig is three slots running t1 and holding ten kept done tasks with their desks up and Boxes stopped.
func keptRig(t *testing.T) (*keepRig, *namedLink) {
	t.Helper()
	k, l := namedRig(t)
	k.h.slots = 3
	k.link.parts["t1"] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box", State: "running"}}
	for i := range 10 {
		id := domain.TaskID(fmt.Sprintf("k%d", i))
		k.taskOn(id)
		k.end(id)
		k.link.parts[string(id)] = []wire.ListedPart{{Name: "desk", State: "running"}, {Name: "box", State: "exited"}}
	}
	return k, l
}

func (k *keepRig) startListed(name domain.BoxName) BoxOutcome {
	k.t.Helper()
	out := k.ensureNamed(name, false)
	if out.Result != BoxStartFailed {
		k.link.mu.Lock()
		k.link.parts["t1"] = append(k.link.parts["t1"], wire.ListedPart{Name: name.Part(), State: "running"})
		k.link.mu.Unlock()
	}
	return out
}

func TestKeptTasksHoldNoSlotForAnExtraBox(t *testing.T) {
	k, l := keptRig(t)
	for _, n := range []domain.BoxName{"api", "web"} {
		if out := k.startListed(n); out.Result == BoxStartFailed {
			t.Fatalf("Box %s on three slots with one running task was refused: %s", n, out.Reason)
		}
	}
	out := k.startListed("db")
	want := "this host has no free slot for Box db: its 3 slots are held by 1 running task. A saved task that needs more than one Box at once declares it with the boxes key, as in \"boxes: 2\""
	if out.Result != BoxStartFailed || out.Reason != want {
		t.Fatalf("a third extra Box got %+v, want refused: %q", out, want)
	}
	if slices.Contains(sentNames(l.sent()), "db") {
		t.Fatal("the refused Box was sent to the runner")
	}
	if out := k.startListed("api"); out.Result == BoxStartFailed {
		t.Fatalf("a Box already running was refused: %s", out.Reason)
	}
}

func TestAReopenedKeptTaskHoldsASlotAgain(t *testing.T) {
	k, _ := keptRig(t)
	k.startListed("api")
	k.reopen("k0")
	out := k.startListed("web")
	want := "this host has no free slot for Box web: its 3 slots are held by 2 running tasks. A saved task that needs more than one Box at once declares it with the boxes key, as in \"boxes: 2\""
	if out.Result != BoxStartFailed || out.Reason != want {
		t.Fatalf("an extra Box with a reopened task got %+v, want refused: %q", out, want)
	}
}

// A named Box asked for while the machine's update is out gets the link moving, so its caller asks again once the link
// is back, and is not refused: the start is not sent and no Box row is written.
func TestANamedBoxOnAMachineWhoseUpdateIsOutWaitsForTheLinkWithoutAStart(t *testing.T) {
	k, l := namedRig(t)
	k.h.c.cfg.Store = updatingStore{readStore{mem: k.mem}}
	out, err := k.h.c.EnsureBox(context.Background(), "t1", "web", false, "")
	if !errors.Is(err, domain.ErrLinkMoving) || out.Result == BoxStartFailed {
		t.Fatalf("a Box start during an update got %+v, %v, want the link moving", out, err)
	}
	if slices.Contains(sentNames(l.sent()), "web") || len(k.namedRows()) != 0 {
		t.Fatalf("the Box was sent %v or written %v during the update", sentNames(l.sent()), k.namedRows())
	}
}

// A Box start the runner answers busy, as while it restarts for an update, or that the link cut, fails no Box: the
// ask waits for the link and asks again, and the start then goes on.
func TestABoxStartAnsweredBusyOrCutWaitsForTheLinkAndFailsNoBox(t *testing.T) {
	for what, cut := range map[string]error{
		"busy":      &wire.Error{Code: wire.CodeBusy, Msg: "this host is restarting for an update"},
		"cancelled": &wire.Error{Code: wire.CodeCancelled, Msg: "the runner is ending"},
		"cut":       errors.New("link: the session closed"),
	} {
		for _, name := range []domain.BoxName{domain.MainBox, "web"} {
			t.Run(what+" "+string(name), func(t *testing.T) { askedAgainAfter(t, cut, name) })
		}
	}
}

func askedAgainAfter(t *testing.T, cut error, name domain.BoxName) {
	k, l := namedRig(t)
	l.err = cut
	if _, err := k.h.c.EnsureBox(context.Background(), "t1", name, false, ""); !errors.Is(err, domain.ErrLinkMoving) {
		t.Fatalf("%v, want the link moving", err)
	}
	l.mu.Lock()
	l.err = nil
	l.mu.Unlock()
	if out := k.ensureNamed(name, false); out.Result != BoxStartedNow {
		t.Fatalf("asked again: %+v", out)
	}
	if rows := k.namedRows(); slices.ContainsFunc(rows, func(r string) bool { return strings.Contains(r, ":"+string(domain.BoxFailed)+":") }) {
		t.Fatalf("rows %v hold a failed Box", rows)
	}
}

// A Box start a cut left starting is asked again when the runner links anew, once, and the Box comes up with no failed row.
func TestABoxStartACutLeftStartingIsAskedAgainOnTheNextLink(t *testing.T) {
	for _, name := range []domain.BoxName{domain.MainBox, "web"} {
		t.Run(string(name), func(t *testing.T) {
			k, l := namedRig(t)
			l.err = errors.New("link: the session closed")
			if _, err := k.h.c.EnsureBox(context.Background(), "t1", name, false, ""); !errors.Is(err, domain.ErrLinkMoving) {
				t.Fatalf("%v, want the link moving", err)
			}
			l.mu.Lock()
			l.err = nil
			l.mu.Unlock()
			k.h.askCutStarts(context.Background())
			k.h.wg.Wait()
			if got := sentNames(l.sent()); len(got) != 2 {
				t.Fatalf("box.start sent for %v, want the cut one and one asked again", got)
			}
			if got := strings.Join(k.namedRows(), "|"); got != name.Field()+":starting:|"+name.Field()+":ready:" {
				t.Fatalf("Box rows %q, want the start asked again to bring it up", got)
			}
		})
	}
}

// A fresh Box start cut and left starting is asked again as a fresh Box: empty, with no setup line.
func TestAFreshBoxStartACutLeftStartingIsAskedAgainAsFresh(t *testing.T) {
	k, l := namedRig(t)
	l.err = errors.New("link: the session closed")
	if _, err := k.h.c.EnsureBox(context.Background(), "t1", "scratch", true, ""); !errors.Is(err, domain.ErrLinkMoving) {
		t.Fatalf("%v, want the link moving", err)
	}
	l.mu.Lock()
	l.err = nil
	l.mu.Unlock()
	k.h.askCutStarts(context.Background())
	k.h.wg.Wait()
	sent := l.sent()
	if len(sent) != 2 {
		t.Fatalf("box.start sent for %v, want the cut one and one asked again", sentNames(sent))
	}
	if s := sent[1]; !s.Fresh || s.Spec == nil || s.Spec.Setup != "" || s.Spec.Warm != nil {
		t.Fatalf("asked again as %+v, want a fresh start with no setup line or warm state", s)
	}
}

// A Box start a desk asks for on the new link before the relink's pass is joined by that pass, not sent twice.
func TestTheRelinkJoinsABoxStartInFlightRatherThanSendingASecond(t *testing.T) {
	k, l := namedRig(t)
	l.gate = make(chan struct{})
	asked := make(chan error, 1)
	go func() {
		_, err := k.h.c.EnsureBox(context.Background(), "t1", "web", false, "")
		asked <- err
	}()
	for len(l.sent()) == 0 {
		time.Sleep(time.Millisecond)
	}
	k.h.askCutStarts(context.Background())
	close(l.gate)
	if err := <-asked; err != nil {
		t.Fatal(err)
	}
	k.h.wg.Wait()
	if got := sentNames(l.sent()); len(got) != 1 {
		t.Fatalf("box.start sent for %v, want the one in flight only", got)
	}
}
