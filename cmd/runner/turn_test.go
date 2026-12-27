package main

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/herdr"
	"github.com/IniZio/moor/internal/domain"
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

// TestEveryWayAnAgentStopsEndsItsTurn covers the stops that left nightly tasks running with no turn end: grok's network
// stall reports an error, a status cleared after a turn says nothing, and Claude Code ends a turn that left shells
// running by reporting working with a message naming them.
func TestEveryWayAnAgentStopsEndsItsTurn(t *testing.T) {
	stall := "Connection stalled: Check your network and send again."
	for _, c := range []struct {
		name  string
		stop  herdr.Status
		state string
		text  string
	}{
		{"an error", herdr.Status{App: "grok", State: "error", Msg: stall}, wire.SessionError, stall},
		{"a cleared status", herdr.Status{}, wire.SessionIdle, ""},
		{"claude waiting on shells", herdr.Status{App: "claude-code", State: "working", Msg: "3 shells still running"}, wire.SessionDone, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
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
			g.desks.core("t1").Report(sessionName, c.stop)
			l := await(t, g.ctx, lines, "the turn's end", func(l wire.TaskWatchLine) bool {
				return l.Task == "t1" && l.Part == wire.SessionPart && l.State != wire.SessionWorking
			})
			if l.State != c.state || l.Turn != 1 || l.Text != c.text {
				t.Fatalf("line %+v, want %s on turn 1 saying %q", l, c.state, c.text)
			}
		})
	}
}

// batches is a log that tells one batch of rows for each read.
type batches struct {
	mu   sync.Mutex
	list [][]domain.TranscriptRow
}

func (b *batches) Next(context.Context) ([]domain.TranscriptRow, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.list) == 0 {
		return nil, nil
	}
	rows := b.list[0]
	b.list = b.list[1:]
	return rows, nil
}

func row(kind domain.EventKind, data any) domain.TranscriptRow {
	raw, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	return domain.TranscriptRow{Kind: kind, Data: raw}
}

func TestATurnEndWaitsForTheLogToTellTheAgentsLastMessageBeforeItTellsTheTurn(t *testing.T) {
	g := newRig(t)
	g.host.tail = &batches{list: [][]domain.TranscriptRow{
		{row(domain.KindTool, domain.ToolData{ID: "a", Name: "Bash", Status: domain.ToolCompleted})},
		{row(domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "All done.", ID: "m1"})},
	}}
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	m := startMsg("t1", 1, 1)
	m.Harness = "claude"
	if err := call(g.ctx, s, wire.KindTaskStart, m, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	g.desks.core("t1").SetStatus(sessionName, "working", "")
	await(t, g.ctx, lines, "the agent working", sessionIs("t1", "working"))
	g.desks.core("t1").SetStatus(sessionName, wire.SessionDone, "")
	told := false
	await(t, g.ctx, lines, "the turn's end", func(l wire.TaskWatchLine) bool {
		if l.Part == wire.TranscriptPart && l.Transcript != nil {
			for _, it := range l.Transcript.Items {
				told = told || it.Kind == string(domain.KindMessage)
			}
		}
		return sessionIs("t1", wire.SessionDone)(l)
	})
	if !told {
		t.Error("the turn was told before the agent's last message was")
	}
}

// backgroundRun starts t1 and has its claude agent end a turn that left a shell running, which the line tells as turn 1.
func backgroundRun(t *testing.T, g *rig) (<-chan wire.TaskWatchLine, func()) {
	t.Helper()
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	core.Report(sessionName, herdr.Status{App: "claude-code", State: "working"})
	await(t, g.ctx, lines, "the agent working", sessionIs("t1", "working"))
	core.Report(sessionName, herdr.Status{App: "claude-code", State: "working", Msg: "2 shells still running"})
	if l := await(t, g.ctx, lines, "the turn's end with shells running", sessionIs("t1", wire.SessionDone)); l.Turn != 1 {
		t.Fatalf("turn %d, want 1", l.Turn)
	}
	return lines, stop
}

// TestATurnTheSessionCountsAfterOneThatLeftShellsRunningIsANewTurn covers a claude run whose shells ran on: Claude Code
// stays working through the turn that left them and the turns on their notifications, so herdr-core counts its first
// turn only once the agent stops, which is a turn after the one the runner told.
func TestATurnTheSessionCountsAfterOneThatLeftShellsRunningIsANewTurn(t *testing.T) {
	g := newRig(t)
	lines, stop := backgroundRun(t, g)
	defer stop()
	core := g.desks.core("t1")
	core.Report(sessionName, herdr.Status{App: "claude-code", State: "working", Msg: "1 shell still running"})
	core.Report(sessionName, herdr.Status{App: "claude-code", State: "working", Msg: "Reading the output"})
	await(t, g.ctx, lines, "the agent working on the notification", sessionIs("t1", "working"))
	core.Report(sessionName, herdr.Status{})
	if l := await(t, g.ctx, lines, "the last turn's end", sessionIs("t1", wire.SessionIdle)); l.Turn != 2 {
		t.Fatalf("turn %d, want 2: one shell fewer is the same end, and the session's first turn comes after it", l.Turn)
	}
}

// TestAWorkingLineAfterATurnThatLeftShellsRunningComesAfterThatEnd covers the first turn of a claude run that left shells
// running: herdr-core has counted no turn yet, so the working line on the notification must still carry the end the runner
// told, or the portal reads it as older than that end.
func TestAWorkingLineAfterATurnThatLeftShellsRunningComesAfterThatEnd(t *testing.T) {
	g := newRig(t)
	lines, stop := backgroundRun(t, g)
	defer stop()
	core := g.desks.core("t1")
	core.Report(sessionName, herdr.Status{App: "claude-code", State: "working", Msg: "Reading the output"})
	if l := await(t, g.ctx, lines, "the agent working on the notification", sessionIs("t1", wire.SessionWorking)); l.Turn != 1 {
		t.Fatalf("working line carries turn %d, want 1: the end of turn 1 came before it", l.Turn)
	}
}

func TestARunnerRestartInTheMiddleKeepsTheTurnsToldInTheBackground(t *testing.T) {
	g := newRig(t)
	lines, stop := backgroundRun(t, g)
	core := g.desks.core("t1")
	core.Report(sessionName, herdr.Status{App: "claude-code", State: "working", Msg: "Reading the output"})
	await(t, g.ctx, lines, "the agent working on the notification", sessionIs("t1", "working"))
	stop()
	s, stop := g.startFake()
	defer stop()
	lines = watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the agent working after the restart", sessionIs("t1", "working"))
	core.Report(sessionName, herdr.Status{})
	if l := await(t, g.ctx, lines, "the last turn's end", sessionIs("t1", wire.SessionIdle)); l.Turn != 2 {
		t.Fatalf("turn %d, want 2 after the restart", l.Turn)
	}
}
