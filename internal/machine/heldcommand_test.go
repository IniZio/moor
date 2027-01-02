package machine

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// commandRig is a running held Box api on r1 with exec 1 started now, and the link whose runner says it exited 3.
func commandRig(t *testing.T) (*keepRig, *execLink, domain.Box) {
	t.Helper()
	k, _ := makeRig(t, 2, wire.ProtoHeldBox)
	l := &execLink{}
	k.h.link, k.h.proto = l, wire.ProtoHeldBox
	b := k.holdBox("api", domain.HeldBoxRunning, "")
	if err := k.mem.StartBoxCommand(context.Background(), b.Key, domain.BoxCommand{N: 1, By: "kai", Command: "make test", StartedAt: k.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	return k, l, b
}

func (k *keepRig) commandOf(b domain.Box) domain.BoxCommand {
	k.t.Helper()
	got, err := k.mem.BoxCommands(context.Background(), b.Key)
	if err != nil || len(got) != 1 {
		k.t.Fatalf("the Box lists %+v, %v, want one command", got, err)
	}
	return got[0]
}

func TestTheEndOfAHeldBoxsCommandIsKeptFromItsWatchLineOnce(t *testing.T) {
	k, _, b := commandRig(t)
	for _, l := range []wire.TaskWatchLine{execLine(string(b.Key), wire.ExecRunning, 0), execLine(string(b.Key), wire.ExecKilled, 143), execLine(string(b.Key), wire.ExecEnded, 0)} {
		l.Exec.N = 1
		k.h.line(context.Background(), l)
	}
	if c := k.commandOf(b); c.Phase != domain.CommandKilled || c.Code != 143 || !c.EndedAt.Equal(k.clock.Now()) {
		t.Errorf("the command reads %+v, want killed with 143 now", c)
	}
}

func TestACommandWhoseEndNoLineTellsIsAskedOfTheRunnerOnce(t *testing.T) {
	k, l, b := commandRig(t)
	ctx := context.Background()
	if err := k.h.settleCommands(ctx); err != nil || len(l.bodies()) != 0 {
		t.Fatalf("a command just started was asked of: %v, %+v", err, l.bodies())
	}
	k.clock.Advance(lookAfter + time.Second)
	for range 2 {
		if err := k.h.settleCommands(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if c := k.commandOf(b); c.Phase != domain.CommandEnded || c.Code != 3 || len(l.bodies()) != 1 {
		t.Errorf("the command reads %+v after %d asks, want ended with 3 after one", c, len(l.bodies()))
	}
}
