package machine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type execLink struct {
	*namedLink
	mu   sync.Mutex
	sent []any
	// cut is what each op comes to once it was sent, nil to answer it.
	cut error
}

func (l *execLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindBoxExec && op != wire.KindBoxExecWait && op != wire.KindBoxExecKill && op != wire.KindBoxScreen {
		return l.namedLink.Open(ctx, op, body, out)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, body)
	if l.cut != nil {
		return nil, l.cut
	}
	switch o := out.(type) {
	case *wire.BoxExecStarted:
		*o = wire.BoxExecStarted{N: 1, Log: "/share/box/web/1.log", RC: "/share/box/web/1.rc"}
	case *wire.BoxExecResult:
		*o = wire.BoxExecResult{Ended: true, ExitCode: 3, Head: "hi\n", Bytes: 3}
	}
	return nopStream{}, nil
}

func (l *execLink) bodies() []any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]any(nil), l.sent...)
}

func execRig(t *testing.T, proto int) (*keepRig, *execLink) {
	t.Helper()
	k, named := namedRig(t)
	l := &execLink{namedLink: named}
	k.h.link, k.h.proto = l, proto
	return k, l
}

func TestABoxExecGoesToTheTasksRunnerAndItsWaitToo(t *testing.T) {
	k, l := execRig(t, wire.ProtoBoxExec)
	ctx := context.Background()
	got, err := k.h.c.BoxExec(ctx, "t1", "web", domain.ExecStart{Command: "make test"})
	if err != nil || got.N != 1 || got.Log != "/share/box/web/1.log" {
		t.Fatalf("BoxExec gave %+v, %v", got, err)
	}
	res, err := k.h.c.BoxExecWait(ctx, "t1", domain.MainBox, 1, 30)
	if err != nil || !res.Ended || res.ExitCode != 3 {
		t.Fatalf("BoxExecWait gave %+v, %v", res, err)
	}
	sent := l.bodies()
	if len(sent) != 2 {
		t.Fatalf("sent %+v, want an exec and a wait", sent)
	}
	ex, ok := sent[0].(wire.BoxExec)
	if !ok || ex.Task != "t1" || ex.Name != "web" || ex.Command != "make test" {
		t.Errorf("box.exec sent %+v", sent[0])
	}
	w, ok := sent[1].(wire.BoxExecWait)
	if !ok || w.Task != "t1" || w.Name != "" || w.N != 1 || w.WaitSeconds != 30 {
		t.Errorf("box.exec.wait sent %+v, want main named as the empty field", sent[1])
	}
}

var (
	firstStart  = domain.ExecStart{Command: "make", Token: "0123456789abcdef0123456789abcdef"}
	repeatStart = domain.ExecStart{Command: "make", Token: firstStart.Token, Repeat: true}
	errCut      = errors.New("link: EOF")
)

// execTokens is the token each box.exec sent carries.
func execTokens(l *execLink) []string {
	var tokens []string
	for _, body := range l.bodies() {
		if ex, ok := body.(wire.BoxExec); ok {
			tokens = append(tokens, ex.Token)
		}
	}
	return tokens
}

func TestAStartAndItsRepeatCarryTheTokenToARunnerThatReadsIt(t *testing.T) {
	k, l := execRig(t, wire.ProtoExecToken)
	l.cut = errCut
	for _, start := range []domain.ExecStart{firstStart, repeatStart} {
		if _, err := k.h.c.BoxExec(context.Background(), "t1", "web", start); !errors.Is(err, errCut) || errors.Is(err, domain.ErrNoExecToken) {
			t.Errorf("a cut %+v gave %v, want one worth asking again", start, err)
		}
	}
	if got := execTokens(l); !slices.Equal(got, []string{firstStart.Token, firstStart.Token}) {
		t.Errorf("sent tokens %q", got)
	}
}

// A runner decodes strictly, so one before ProtoExecToken is sent no token, and a repeat there could run the command twice.
func TestAnOlderRunnerIsSentNoTokenAndNoRepeat(t *testing.T) {
	k, l := execRig(t, wire.ProtoExecToken-1)
	if _, err := k.h.c.BoxExec(context.Background(), "t1", "web", firstStart); err != nil {
		t.Errorf("a start on an older runner gave %v", err)
	}
	l.cut = errCut
	for _, start := range []domain.ExecStart{firstStart, repeatStart} {
		if _, err := k.h.c.BoxExec(context.Background(), "t1", "web", start); !errors.Is(err, domain.ErrNoExecToken) {
			t.Errorf("%+v on an older runner gave %v, want ErrNoExecToken", start, err)
		}
	}
	if got := execTokens(l); !slices.Equal(got, []string{"", ""}) {
		t.Errorf("sent tokens %q, want the two starts with none and no repeat", got)
	}
}

func TestABoxExecKillGoesToTheTasksRunner(t *testing.T) {
	k, l := execRig(t, wire.ProtoBoxExec)
	got, err := k.h.c.BoxExecKill(context.Background(), "t1", "web", 1)
	if err != nil || !got.Ended || got.ExitCode != 3 {
		t.Fatalf("BoxExecKill gave %+v, %v", got, err)
	}
	sent := l.bodies()
	if len(sent) != 1 {
		t.Fatalf("sent %+v, want one kill", sent)
	}
	if kl, ok := sent[0].(wire.BoxExecKill); !ok || kl.Task != "t1" || kl.Name != "web" || kl.N != 1 {
		t.Errorf("box.exec.kill sent %+v", sent[0])
	}
}

func TestABoxExecOnARunnerBeforeBoxExecIsRefusedNamingItsProtocol(t *testing.T) {
	k, l := execRig(t, wire.ProtoNamedBox)
	ctx := context.Background()
	_, err := k.h.c.BoxExec(ctx, "t1", "web", domain.ExecStart{Command: "make test"})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "protocol 6") {
		t.Errorf("BoxExec on a protocol 6 runner gave %v, want a refusal naming protocol 6", err)
	}
	if _, err := k.h.c.BoxExecWait(ctx, "t1", "web", 1, 30); !errors.Is(err, domain.ErrRefused) {
		t.Errorf("BoxExecWait on a protocol 6 runner gave %v, want a refusal", err)
	}
	if _, err := k.h.c.BoxExecKill(ctx, "t1", "web", 1); !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "protocol 6") {
		t.Errorf("BoxExecKill on a protocol 6 runner gave %v, want a refusal naming protocol 6", err)
	}
	if sent := l.bodies(); len(sent) != 0 {
		t.Fatalf("sent %+v to a runner that cannot serve them", sent)
	}
}

func TestABoxExecReachesAHeldBoxNoTaskWorksIn(t *testing.T) {
	k, _ := makeRig(t, 2, wire.ProtoHeldBox)
	l := &execLink{}
	k.h.link, k.h.proto = l, wire.ProtoBoxExec
	t.Cleanup(k.h.c.hold(k.h))
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	ctx := context.Background()
	got, err := k.h.c.BoxExec(ctx, b.Key, domain.MainBox, domain.ExecStart{Command: "echo hi"})
	if err != nil || got.N != 1 {
		t.Fatalf("BoxExec in a held Box gave %+v, %v", got, err)
	}
	_, waitErr := k.h.c.BoxExecWait(ctx, b.Key, domain.MainBox, 1, 5)
	_, killErr := k.h.c.BoxExecKill(ctx, b.Key, domain.MainBox, 1)
	if waitErr != nil || killErr != nil {
		t.Fatalf("BoxExecWait gave %v, BoxExecKill %v", waitErr, killErr)
	}
	sent := l.bodies()
	if len(sent) != 3 {
		t.Fatalf("sent %+v, want an exec, a wait and a kill", sent)
	}
	want := heldFence(b.Key)
	fences := []wire.Fence{}
	for _, body := range sent {
		fences = append(fences, fenceOfBody(body))
	}
	if !slices.Equal(fences, []wire.Fence{want, want, want}) {
		t.Errorf("the ops carried fences %+v, want the held Box's %+v", fences, want)
	}
	if ex, _ := sent[0].(wire.BoxExec); ex.Command != "echo hi" || ex.Dir != "" {
		t.Errorf("box.exec sent %+v", ex)
	}
}

func fenceOfBody(body any) wire.Fence {
	switch x := body.(type) {
	case wire.BoxExec:
		return x.Fence
	case wire.BoxExecWait:
		return x.Fence
	case wire.BoxExecKill:
		return x.Fence
	}
	return wire.Fence{}
}

// execDirs is the Dir each box.exec sent says its command starts in.
func execDirs(l *execLink) []string {
	var dirs []string
	for _, body := range l.bodies() {
		if ex, ok := body.(wire.BoxExec); ok {
			dirs = append(dirs, ex.Dir)
		}
	}
	return dirs
}

func TestAnExecInAHeldBoxStartsInWorkspaceWhereSSHLandsWhetherOrNoTaskWorksInIt(t *testing.T) {
	k, _ := makeRig(t, 2, wire.ProtoHeldBox)
	l := &execLink{}
	k.h.link, k.h.proto = l, wire.ProtoBoxExec
	t.Cleanup(k.h.c.hold(k.h))
	k.taskOn("t1")
	free, worked := k.holdBox("free", domain.HeldBoxRunning, ""), k.holdBox("worked", domain.HeldBoxRunning, "t1")
	for _, b := range []domain.Box{free, worked} {
		if _, err := k.h.c.BoxExec(context.Background(), b.Key, domain.MainBox, domain.ExecStart{Command: "pwd"}); err != nil {
			t.Fatal(err)
		}
	}
	if dirs := execDirs(l); !slices.Equal(dirs, []string{"", ""}) {
		t.Errorf("commands in held Boxes started in %q below /workspace, want /workspace itself twice", dirs)
	}
}

func TestAnExecInATasksBoxStartsInTheTasksTree(t *testing.T) {
	k, l := execRig(t, wire.ProtoBoxExec)
	k.h.c.cfg.Store = recordsStore{readStore: k.h.c.cfg.Store.(readStore), locks: map[domain.TaskID]*domain.Lock{
		"t1": {Layout: domain.LayoutPerRepo, Repos: []domain.LockRepo{{Repo: appRepo.String(), Tree: true}}},
	}}
	if _, err := k.h.c.BoxExec(context.Background(), "t1", "web", domain.ExecStart{Command: "pwd"}); err != nil {
		t.Fatal(err)
	}
	if dirs := execDirs(l); !slices.Equal(dirs, []string{"app"}) {
		t.Errorf("a command in task t1's Box started in %q, want its tree app", dirs)
	}
}

func TestAnExecInTheBoxOfATaskThatNoLongerHasASessionIsRefused(t *testing.T) {
	k, l := execRig(t, wire.ProtoBoxExec)
	if _, err := k.svc.End(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.h.c.BoxExec(context.Background(), "t1", "web", domain.ExecStart{Command: "pwd"}); !errors.Is(err, domain.ErrNoSession) {
		t.Errorf("BoxExec in the Box of an ended task gave %v, want no session", err)
	}
	if sent := l.bodies(); len(sent) != 0 {
		t.Errorf("sent %+v for a task with no session", sent)
	}
}
