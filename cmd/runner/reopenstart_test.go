package main

import (
	"context"
	"maps"
	"slices"
	"strings"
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
// before its agent starts, and is typed the reopen line in place of its prompt with the line that reopened it after a
// blank line, as one prompt the agent answers in one turn.
func TestAReopenedStartLeavesTheSummaryInTheDeskThenTypesTheReopenLineWithTheHeldLine(t *testing.T) {
	handover := "# The conversation so far\n\n> Mia wrote: also add a test\n"
	sent, wrote := reopenTyped(t, handover, []wire.HeldLine{{ID: "l1", Text: "and add a test"}})
	if want := []string{runner.ReopenLine + "\n\nand add a test"}; !slices.Equal(sent, want) {
		t.Fatalf("the second run got %q, want %q: the reopen line and the held line in one prompt", sent, want)
	}
	if got := wrote[runner.HandoverFile]; got != handover {
		t.Errorf("%s holds %q, want the summary the start carried", runner.HandoverFile, got)
	}
	if got := wrote[runner.PromptFile]; got != "fix the build" {
		t.Errorf("%s holds %q, want the prompt kept for a later launch", runner.PromptFile, got)
	}
}

// Every line held for a reopened start goes in the reopen line's prompt, in order, each after a blank line, its
// writer's line kept.
func TestAReopenedStartTypesEveryHeldLineInTheOnePrompt(t *testing.T) {
	held := []wire.HeldLine{{ID: "l1", Text: "Mia wrote on GitHub:\nwhy did the build fail?"}, {ID: "l2", Text: "and add a test"}}
	sent, _ := reopenTyped(t, "# The conversation so far\n", held)
	want := []string{runner.ReopenLine + "\n\nMia wrote on GitHub:\nwhy did the build fail?\n\nand add a test"}
	if !slices.Equal(sent, want) {
		t.Fatalf("the second run got %q, want %q", sent, want)
	}
}

// A reopened start with no line held, as when the portal could not read them, types the reopen line alone, which
// promises no message.
func TestAReopenedStartWithNoHeldLineTypesTheReopenLineAlone(t *testing.T) {
	sent, _ := reopenTyped(t, "# The conversation so far\n", nil)
	if !slices.Equal(sent, []string{runner.ReopenLine}) {
		t.Fatalf("the second run got %q, want the reopen line alone", sent)
	}
	if strings.Contains(runner.ReopenLine, "follows") {
		t.Errorf("the reopen line %q promises a message that may not come", runner.ReopenLine)
	}
}

// reopenTyped runs a task, releases it and starts it again with handover and held, and gives what the second run was
// typed once its tools were listed and the files written to its desk.
func reopenTyped(t *testing.T, handover string, held []wire.HeldLine) ([]string, map[string]string) {
	t.Helper()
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
	again.Handover, again.Held = handover, held
	if err := call(g.ctx, s, wire.KindTaskStart, again, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the second run live", func(l wire.TaskWatchLine) bool { return sessionIs("t1", "live")(l) && l.Run == 2 })
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	for _, l := range held {
		await(t, g.ctx, lines, "the held line noted out", func(w wire.TaskWatchLine) bool {
			return noteIs("t1", domain.NoteText(domain.PhaseLineOut, l.ID))(w) && w.Run == 2
		})
	}
	await(t, g.ctx, lines, "the second run's prompt noted", func(l wire.TaskWatchLine) bool { return noteIs("t1", domain.PhasePrompt)(l) && l.Run == 2 })
	mu.Lock()
	defer mu.Unlock()
	return g.desks.core("t1").Sent(sessionName), maps.Clone(wrote)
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
