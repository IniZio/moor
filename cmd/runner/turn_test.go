package main

import (
	"os"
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

func TestATurnsEndCarriesWhatTheClaudeSessionSpentAndAHarnessWithNoReaderNothing(t *testing.T) {
	transcript, err := os.ReadFile("../../internal/adapter/transcript/testdata/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	g := newRig(t)
	g.host.transcript = string(transcript)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	claude, standin := startMsg("t1", 1, 1), startMsg("t2", 1, 1)
	claude.Harness = "claude"
	got := map[string]*wire.Usage{}
	for _, m := range []wire.TaskStart{claude, standin} {
		if err := call(g.ctx, s, wire.KindTaskStart, m, nil); err != nil {
			t.Fatal(err)
		}
		await(t, g.ctx, lines, "the session live", sessionIs(m.Task, "live"))
		g.desks.core(m.Task).SetStatus(sessionName, "working", "")
		await(t, g.ctx, lines, "the agent working", sessionIs(m.Task, "working"))
		g.desks.core(m.Task).SetStatus(sessionName, wire.SessionDone, "")
		got[m.Task] = await(t, g.ctx, lines, "the turn's end", sessionIs(m.Task, wire.SessionDone)).Usage
	}
	if u := got["t1"]; u == nil || u.Steps != 4 || u.Tokens != 3907 || u.Model != "claude-sonnet-5-1" {
		t.Errorf("the claude session's turn spent %+v", u)
	}
	if got["t2"] != nil {
		t.Errorf("the standin session's turn says it spent %+v, it has no reader", got["t2"])
	}
}
