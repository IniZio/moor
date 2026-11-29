package main

import (
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestTheSessionLineSaysWhenTheAgentsTurnEnded(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	g.desks.core("t1").SetStatus(sessionName, "working", "")
	await(t, g.ctx, lines, "the agent working", sessionIs("t1", "working"))
	g.desks.core("t1").SetStatus(sessionName, wire.SessionDone, "")
	if l := await(t, g.ctx, lines, "the agent's turn ended", sessionIs("t1", wire.SessionDone)); l.Turn != 1 {
		t.Fatalf("turn %d, want the session's first", l.Turn)
	}
}
