package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// dropOnce is a link that drops the first term.send, as a link that drops or a portal replica that stops mid-tick does.
type dropOnce struct {
	*fakeLink
	dropped bool
}

func (d *dropOnce) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op == wire.KindTermSend && !d.dropped {
		d.dropped = true
		return nil, errors.New("the link dropped")
	}
	return d.fakeLink.Open(ctx, op, body, out)
}

// A wake whose line the link lost leaves a running task whose agent idles until its time limit, so the next tick types
// the line again under the same id, and once it went out no tick types it again.
func TestAWakeLineTheLinkDroppedIsTypedAgainOnTheNextTickAndOnlyUntilItIsOut(t *testing.T) {
	k, ended := startsRig(t)
	k.h.link = &dropOnce{fakeLink: k.link}
	*ended = true
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Running || len(k.link.sends) != 0 {
		t.Fatalf("t1 is %s with %d lines typed, want running with the one send dropped", got.State, len(k.link.sends))
	}
	k.tickOnce()
	line, _, _ := k.h.c.cfg.StartsEnded(context.Background(), "t1")
	want := domain.StartsEndedLineID(k.load("t1").Run, line)
	if s := k.link.sends; len(s) != 1 || s[0].ID != want || s[0].Text != line {
		t.Fatalf("sent %+v, want the line once more under %s", s, want)
	}
	k.tickOnce()
	if n := len(k.link.sends); n != 1 {
		t.Fatalf("the line was typed %d times once it went out", n)
	}
}

// A running task whose started tasks have all ended but which never waited for them gets no line of how they ended.
func TestARunningTaskThatNeverWaitedGetsNoLineOfItsStartedTasks(t *testing.T) {
	k := boxRig(t, wire.ProtoBox)
	k.h.slots = 1
	k.h.c.cfg.Store = slotStore{readStore{mem: k.mem}}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.StartsEnded = func(context.Context, domain.TaskID) (string, bool, error) {
		return domain.StartsEndedPrefix + " Docs #t2 done, no result published.", true, nil
	}
	k.tickOnce()
	k.tickOnce()
	if s := k.link.sends; len(s) != 0 {
		t.Fatalf("sent %+v to a task that never waited", s)
	}
}

// tickOnce types again the lines wakes owe, then places, as a tick does.
func (k *keepRig) tickOnce() {
	k.t.Helper()
	k.h.retypeWakeLines(context.Background())
	k.placeOnce()
}
