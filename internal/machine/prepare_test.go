package machine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// saveLink is a runner that serves warm.save and warm.check. It answers each with the next of its errors, if any is
// left, and a check with check.
type saveLink struct {
	*boxLink
	asked []string
	errs  []error
	check wire.WarmCheckReply
}

func (l *saveLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindWarmSave && op != wire.KindWarmCheck {
		return l.boxLink.Open(ctx, op, body, out)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, string(op))
	if len(l.errs) > 0 {
		err := l.errs[0]
		if l.errs = l.errs[1:]; err != nil {
			return nil, err
		}
	}
	switch r := out.(type) {
	case *wire.WarmSaveReply:
		r.State = wire.WarmState{Key: body.(wire.WarmSave).Key, Image: "img", Volume: "vol"}
	case *wire.WarmCheckReply:
		*r = l.check
	}
	return nopStream{}, nil
}

func prepareRig(t *testing.T) (*keepRig, *saveLink, *pickWarm) {
	t.Helper()
	k, bl := lazyRig(t)
	k.h.proto = wire.Proto
	l := &saveLink{boxLink: bl}
	k.h.link = l
	repo, ctx := domain.Repo{Host: "forge.example", Path: "acme/app"}, context.Background()
	w := k.h.c.cfg.Warm.(*pickWarm)
	w.prep = domain.WarmRow{Repo: repo, Machine: "r1", Key: "k1", Phase: domain.WarmPreparing, Task: "t1"}
	mark := domain.Prepare{Machine: "r1", Key: "k1", Setup: "make setup"}
	if _, err := k.svc.StartPrepare(ctx, domain.PrepareStart{ID: "t1", Repo: repo, Commit: "c1", By: "ann", Prompt: "p", Mark: mark}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := k.svc.Report(ctx, "t1", r); err != nil {
			t.Fatal(err)
		}
	}
	return k, l, w
}

func TestAPrepareTasksBoxStartsPlainAndIsSavedAndCheckedBeforeTheAgentGetsIt(t *testing.T) {
	k, l, w := prepareRig(t)
	got := k.ensure("t1")
	if got.Result != BoxStartedNow || got.SetupFailed != "" || w.prep.Phase != domain.WarmReady || w.prep.Image != "img" || w.prep.Volume != "vol" {
		t.Fatalf("box %+v, state %+v, want one offered", got, w.prep)
	}
	if !slices.Equal(l.asked, []string{"warm.save", "warm.check"}) {
		t.Errorf("the runner was asked %q", l.asked)
	}
	if s := l.sent()[0].Spec; s.Warm != nil || s.Setup != "make setup" {
		t.Errorf("the Box was made from %+v, want the plain image and the setup command", s)
	}
	k.ensure("t1")
	if len(l.asked) != 2 {
		t.Errorf("a later start saved again: %q", l.asked)
	}
}

func TestAStateThatIsNotOfferedSaysWhyToTheAgent(t *testing.T) {
	refuse := func(code wire.Code, msg string) []error { return []error{&wire.Error{Code: code, Msg: msg}} }
	for name, c := range map[string]struct {
		arrange func(*keepRig, *saveLink)
		want    string
		asked   int
	}{
		"setup failed": {func(_ *keepRig, l *saveLink) { l.reply.SetupFailed = "make: Error 2" }, "make: Error 2", 0},
		"setup changed": {func(k *keepRig, _ *saveLink) {
			k.h.c.cfg.Setup = func(context.Context, domain.Task) (string, error) { return "make", nil }
		}, "setup command changed", 0},
		"the second run fails": {func(_ *keepRig, l *saveLink) { l.check.SetupFailed = "database exists" }, "second time\ndatabase exists", 2},
		"the disk is full":     {func(_ *keepRig, l *saveLink) { l.errs = refuse(wire.CodeInternal, "disk full") }, "could not be saved: disk full", 1},
		"an old runner":        {func(_ *keepRig, l *saveLink) { l.errs = refuse(wire.CodeUnknownOp, "") }, "runner is too old", 1},
	} {
		t.Run(name, func(t *testing.T) {
			k, l, w := prepareRig(t)
			c.arrange(k, l)
			if got := k.ensure("t1"); got.Result != BoxStartedNow || !strings.Contains(got.SetupFailed, c.want) {
				t.Errorf("the agent is told %+v, want %q", got, c.want)
			}
			if w.prep.Phase != domain.WarmFailed || w.prep.Image != "" || len(l.asked) != c.asked {
				t.Errorf("state %+v after %q", w.prep, l.asked)
			}
		})
	}
}

func TestASaveCutShortIsSentAgainAndNoCommandRunsInTheBoxBefore(t *testing.T) {
	k, l, w := prepareRig(t)
	ctx, cut := context.Background(), errors.New("link closed")
	l.errs = []error{cut, nil, cut}
	if _, err := k.h.c.EnsureBox(ctx, "t1", domain.MainBox, false, ""); !errors.Is(err, cut) || w.prep.Phase != domain.WarmSaving {
		t.Fatalf("err %v, state %+v, want a save to send again", err, w.prep)
	}
	if _, err := k.h.c.BoxExec(ctx, "t1", domain.MainBox, domain.ExecStart{Command: "rm -rf x"}); !errors.Is(err, domain.ErrRefused) {
		t.Errorf("a command before the state is saved: %v", err)
	}
	for range 2 {
		k.h.resumeSaves(ctx)
		k.h.wg.Wait()
	}
	if want := []string{"warm.save", "warm.save", "warm.check", "warm.check"}; !slices.Equal(l.asked, want) || w.prep.Phase != domain.WarmReady {
		t.Errorf("asked %q, state %+v", l.asked, w.prep)
	}
	if _, err := k.h.c.BoxExec(ctx, "t1", domain.MainBox, domain.ExecStart{Command: "ls"}); err != nil {
		t.Errorf("a command after it: %v", err)
	}
}

func TestABoxStartAfterASaveNobodyHeardOfTellsThatTheStateFailed(t *testing.T) {
	k, l, w := prepareRig(t)
	cut := errors.New("link closed")
	l.errs = []error{cut}
	if _, err := k.h.c.EnsureBox(context.Background(), "t1", domain.MainBox, false, ""); !errors.Is(err, cut) {
		t.Fatal(err)
	}
	l.errs = []error{&wire.Error{Code: wire.CodeInternal, Msg: "disk full"}}
	k.h.resumeSaves(context.Background())
	k.h.wg.Wait()
	if w.prep.Phase != domain.WarmFailed {
		t.Fatalf("state %+v", w.prep)
	}
	for range 2 {
		if got := k.ensure("t1"); !strings.Contains(got.StateFailed, "could not be saved: disk full") {
			t.Errorf("the agent is told %+v", got)
		}
	}
}

func TestNoOtherBoxStartsBeforeTheStateIsSaved(t *testing.T) {
	k, l, w := prepareRig(t)
	k.h.slots = 3
	got, err := k.h.c.EnsureBox(context.Background(), "t1", "web", true, "")
	if err != nil || got.Result != BoxStartFailed || !strings.Contains(got.Reason, "main first") || len(l.sent()) != 0 {
		t.Fatalf("another Box before main: %+v, %v", got, err)
	}
	if k.ensure("t1"); w.prep.Phase != domain.WarmReady || !l.sent()[0].Spec.Save {
		t.Fatalf("state %+v from %+v", w.prep, l.sent())
	}
	if got, err := k.h.c.EnsureBox(context.Background(), "t1", "web", true, ""); err != nil || got.Result == BoxStartFailed {
		t.Errorf("another Box after it: %+v, %v", got, err)
	}
	if last := l.sent()[len(l.sent())-1]; last.Spec.Save {
		t.Error("a Box beside main was marked to be saved")
	}
}

func TestAFirstStartNamesTheFilesPutBackOnce(t *testing.T) {
	k, l := lazyRig(t)
	k.taskOn("t1")
	l.reply.PutBack = "moor: put back .env"
	if got := k.ensure("t1"); got.PutBack != l.reply.PutBack {
		t.Errorf("the first start told %+v", got)
	}
	if got := k.ensure("t1"); got.PutBack != "" {
		t.Errorf("a later start told %+v", got)
	}
}

func TestAPrepareTaskWaitsForItsMachinesRunnerToServeWarmSaveAndThenStarts(t *testing.T) {
	k, _ := lazyRig(t)
	k.h.proto, k.h.slots = wire.ProtoForgeClone, 1
	ctx, repo := context.Background(), domain.Repo{Host: "forge.example", Path: "acme/app"}
	mark := domain.Prepare{Machine: "r1", Key: "k1", Setup: "make setup"}
	if _, err := k.svc.StartPrepare(ctx, domain.PrepareStart{ID: "t1", Repo: repo, By: "ann", Prompt: "p", Mark: mark}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t2", Repo: appRepo, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.place()
	k.place()
	if got := k.load("t1"); got.State != domain.Queued || k.notes("t1", domain.PhaseQueuedForRunner) != 1 {
		t.Fatalf("on a runner with no warm.save the Prepare task is %s (%q), want queued with one note: %+v", got.State, got.Failure, k.mem.Events("t1"))
	}
	if got := k.load("t2"); got.State != domain.Running {
		t.Errorf("the next task is %s, want running on the free slot", got.State)
	}
	k.h.proto, k.h.slots = wire.Proto, 2
	k.place()
	if got := k.load("t1"); got.State != domain.Running {
		t.Errorf("after the runner's update the Prepare task is %s (%q), want running", got.State, got.Failure)
	}
}

func TestAnotherMachineLeavesAPrepareTaskAndSaysWhereItWaits(t *testing.T) {
	k, _ := lazyRig(t)
	mark := domain.Prepare{Machine: "r2", Key: "k1", Setup: "make setup"}
	if _, err := k.svc.StartPrepare(context.Background(), domain.PrepareStart{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, By: "ann", Prompt: "p", Mark: mark}); err != nil {
		t.Fatal(err)
	}
	k.h.slots = 1
	k.place()
	if k.load("t1").State != domain.Queued || k.notes("t1", domain.PhaseQueuedForMachine) != 1 {
		t.Error("r1 took a task that prepares r2, or left it without a word")
	}
}
