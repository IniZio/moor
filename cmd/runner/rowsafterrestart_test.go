package main

import (
	"os"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// A runner that restarts while a claude agent is on a turn is not sent the task's start again, since the task runs, so
// it must still read the agent's log: the rows of the calls the agent makes after the restart are told, and so are the
// agent's last message and what the turn spent, at the turn's end.
func TestARunnerRestartWhileATurnRunsKeepsTellingTheLogsRows(t *testing.T) {
	spent, err := os.ReadFile("../../internal/adapter/transcript/testdata/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	g := newRig(t)
	g.host.tail = &batches{}
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	m := startMsg("t1", 1, 1)
	m.Harness = "claude"
	if err := call(g.ctx, s, wire.KindTaskStart, m, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	g.desks.core("t1").SetStatus(sessionName, "working", "")
	await(t, g.ctx, lines, "the agent working", sessionIs("t1", "working"))
	stop()

	g.host.mu.Lock()
	g.host.transcript = string(spent)
	g.host.mu.Unlock()
	g.host.tail = &batches{list: [][]domain.TranscriptRow{
		{row(domain.KindTool, domain.ToolData{ID: "after", Name: "box_exec", Status: domain.ToolCompleted})},
		{row(domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "All done.", ID: "m1"})},
	}}
	s, stop = g.startFake()
	defer stop()
	lines = watch(t, g.ctx, s)
	await(t, g.ctx, lines, "the agent working after the restart", sessionIs("t1", "working"))
	g.desks.core("t1").SetStatus(sessionName, wire.SessionDone, "")
	end, told := awaitTurnEnd(t, g, lines, "t1")
	if !told[string(domain.KindTool)] {
		t.Error("the tool call the agent made after the runner restarted was never told")
	}
	if !told[string(domain.KindMessage)] {
		t.Error("the turn's end after the restart was told before the agent's last message")
	}
	if u := end.Usage; u == nil || u.Steps != 4 || u.Tokens != 3907 || u.Model != "claude-sonnet-5-1" {
		t.Errorf("the turn's end after the restart says it spent %+v", u)
	}
}

// awaitTurnEnd waits for the task's turn to end and gives its line and the kinds of the rows told before it.
func awaitTurnEnd(t *testing.T, g *rig, lines <-chan wire.TaskWatchLine, task string) (wire.TaskWatchLine, map[string]bool) {
	t.Helper()
	told := map[string]bool{}
	end := await(t, g.ctx, lines, "the turn's end after the restart", func(l wire.TaskWatchLine) bool {
		if l.Task == task && l.Part == wire.TranscriptPart && l.Transcript != nil {
			for _, it := range l.Transcript.Items {
				told[it.Kind] = true
			}
		}
		return sessionIs(task, wire.SessionDone)(l)
	})
	return end, told
}
