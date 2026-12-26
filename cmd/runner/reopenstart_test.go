package main

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/herdr"
	"github.com/IniZio/moor/internal/adapter/herdr/herdrtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// A task started again after its containers were removed has the written summary of its conversation put in its desk
// before its agent starts, and is typed the reopen line in place of its prompt, then the line that reopened it.
func TestAReopenedStartLeavesTheSummaryInTheDeskThenTypesTheReopenLineAndTheHeldLine(t *testing.T) {
	g := newRig(t)
	g.promptWait = time.Hour
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	released(t, g, s, lines)

	var mu sync.Mutex
	wrote := map[string]string{}
	g.desks.core("t1").SetExec(func(_ context.Context, q herdr.ExecReq) herdr.ExecResult {
		mu.Lock()
		defer mu.Unlock()
		wrote[q.Argv[len(q.Argv)-1]] = q.Env["MOOR_PROMPT"]
		return herdrtest.Exit(0, "")
	})
	again := typedStart("t1", 2, "fix the build")
	again.Handover = "# The conversation so far\n\n> Mia wrote: also add a test\n"
	again.Held = []wire.HeldLine{{ID: "l1", Text: "and add a test"}}
	if err := call(g.ctx, s, wire.KindTaskStart, again, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the second run live", func(l wire.TaskWatchLine) bool { return sessionIs("t1", "live")(l) && l.Run == 2 })
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the second run's prompt noted", func(l wire.TaskWatchLine) bool { return noteIs("t1", domain.PhasePrompt)(l) && l.Run == 2 })
	if sent := g.desks.core("t1").Sent(sessionName); !slices.Equal(sent, []string{runner.ReopenLine, "and add a test"}) {
		t.Fatalf("the second run got %q, want the reopen line and then the held line", sent)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := wrote[runner.HandoverFile]; got != again.Handover {
		t.Errorf("%s holds %q, want the summary the start carried", runner.HandoverFile, got)
	}
	if got := wrote[runner.PromptFile]; got != "fix the build" {
		t.Errorf("%s holds %q, want the prompt kept for a later launch", runner.PromptFile, got)
	}
}

// A runner that cannot write the summary does not start the task without it.
func TestAReopenedStartFailsWhenTheSummaryCannotBeWritten(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	g.desks.core("t1").SetExec(func(_ context.Context, q herdr.ExecReq) herdr.ExecResult {
		if q.Argv[len(q.Argv)-1] == runner.HandoverFile {
			return herdrtest.Exit(1, "disk full")
		}
		return herdrtest.Exit(0, "")
	})
	again := typedStart("t1", 2, "fix the build")
	again.Handover = "# The conversation so far\n"
	if err := call(g.ctx, s, wire.KindTaskStart, again, nil); err == nil {
		t.Fatal("the start succeeded with no summary in the desk")
	}
	if sent := g.desks.core("t1").Sent(sessionName); len(sent) != 0 {
		t.Fatalf("typed %q into a desk with no summary", sent)
	}
}
