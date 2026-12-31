package machine

import (
	"context"
	"errors"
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
}

func (l *execLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindBoxExec && op != wire.KindBoxExecWait && op != wire.KindBoxExecKill && op != wire.KindBoxScreen {
		return l.namedLink.Open(ctx, op, body, out)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, body)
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
	got, err := k.h.c.BoxExec(ctx, "t1", "web", "make test")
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
	_, err := k.h.c.BoxExec(ctx, "t1", "web", "make test")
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
	got, err := k.h.c.BoxExec(ctx, b.Key, domain.MainBox, "echo hi")
	if err != nil || got.N != 1 {
		t.Fatalf("BoxExec in a held Box gave %+v, %v", got, err)
	}
	if res, err := k.h.c.BoxExecWait(ctx, b.Key, domain.MainBox, 1, 5); err != nil || !res.Ended {
		t.Fatalf("BoxExecWait gave %+v, %v", res, err)
	}
	if res, err := k.h.c.BoxExecKill(ctx, b.Key, domain.MainBox, 1); err != nil || !res.Ended {
		t.Fatalf("BoxExecKill gave %+v, %v", res, err)
	}
	sent := l.bodies()
	if len(sent) != 3 {
		t.Fatalf("sent %+v, want an exec, a wait and a kill", sent)
	}
	want := heldFence(b.Key)
	if ex, ok := sent[0].(wire.BoxExec); !ok || ex.Fence != want || ex.Command != "echo hi" || ex.Dir != "" {
		t.Errorf("box.exec sent %+v, want the held Box's fence %+v", sent[0], want)
	}
	if w, ok := sent[1].(wire.BoxExecWait); !ok || w.Fence != want {
		t.Errorf("box.exec.wait sent %+v", sent[1])
	}
	if kl, ok := sent[2].(wire.BoxExecKill); !ok || kl.Fence != want {
		t.Errorf("box.exec.kill sent %+v", sent[2])
	}
}
