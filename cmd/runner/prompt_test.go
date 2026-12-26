package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/herdr"
	"github.com/IniZio/moor/internal/adapter/herdr/herdrtest"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func typedStart(task string, run int64, prompt string) wire.TaskStart {
	s := startMsg(task, run, 1)
	s.Prompt, s.TypePrompt = prompt, true
	return s
}

// listTools labels the task's live session with launch, as the desk's wrapper does when it starts the harness, then
// says launch listed the moor tools, as its MCP URL names it.
func listTools(g *rig, s *link.Session, launch string) error {
	g.desks.core("t1").Label(sessionName, runner.LaunchLabel, launch)
	return call(g.ctx, s, wire.KindTermTools, wire.TermTools{Task: "t1", Launch: launch}, nil)
}

func TestAStartedSessionGetsItsPromptOnceTheTaskListsTheMoorTools(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	if sent := core.Sent(sessionName); len(sent) != 0 {
		t.Fatalf("typed %q before the task listed the moor tools", sent)
	}
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, &held); err != nil || !held.Held {
		t.Fatalf("a person's line before the prompt is held behind it: %+v %v", held, err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := listTools(g, s, "L1"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build\n\nand add a test"}) {
		t.Fatalf("typed %q, want the prompt once and then the held line, in one prompt", sent)
	}
}

func TestThePromptGoesAtTheDeadlineWhenTheToolsAreNeverListed(t *testing.T) {
	g := newRig(t)
	g.promptWait = 50 * time.Millisecond
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	g.desks.core("t1").Label(sessionName, runner.LaunchLabel, "L1")
	await(t, g.ctx, lines, "the late line", noteIs("t1", domain.NoteText(domain.PhasePrompt, runner.ToolsLate)))
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	if sent := g.desks.core("t1").Sent(sessionName); !slices.Equal(sent, []string{"fix the build"}) {
		t.Fatalf("typed %q, want the prompt once", sent)
	}
}

func TestTheFirstLaunchGetsThePromptOnceAndARunnerRestartTypesItNoMore(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	stop()

	s, stop = g.startFake()
	lines = watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	core := g.desks.core("t1")
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build"}) {
		t.Fatalf("after a runner restart typed %q, want the held prompt once", sent)
	}
	core.Exit(sessionName, 1)
	await(t, g.ctx, lines, "the session finished", sessionIs("t1", wire.SessionFinished))
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 2, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the relaunch live", func(l wire.TaskWatchLine) bool { return sessionIs("t1", "live")(l) && l.Run == 2 })
	if sent := core.Sent(sessionName); len(sent) != 0 {
		t.Fatalf("the relaunch was typed %q before it listed the tools", sent)
	}
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the relaunch's line noted", noteIs("t1", domain.NoteText(domain.PhasePrompt, runner.RestartNote)))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{runner.RestartLine}) {
		t.Fatalf("the relaunch got %q, want the restart line once", sent)
	}
	stop()
}

func TestAListingOfAnEarlierLaunchLeavesTheNextLaunchsPromptHeld(t *testing.T) {
	g := newRig(t)
	g.promptWait = time.Hour
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	core.Label(sessionName, runner.LaunchLabel, "L1")
	core.Exit(sessionName, 1)
	await(t, g.ctx, lines, "the session finished", sessionIs("t1", wire.SessionFinished))
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 2, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	core.Label(sessionName, runner.LaunchLabel, "L2")
	if err := call(g.ctx, s, wire.KindTermTools, wire.TermTools{Task: "t1", Launch: "L1"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build"}) {
		t.Fatalf("the earlier launch's listing then the second's typed %q, want the prompt once", sent)
	}
}

func TestAnOldImagesHarnessTakesThePromptAtLaunchAndIsNeverTypedTo(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted at start", noteIs("t1", domain.PhasePrompt))
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	if sent := g.desks.core("t1").Sent(sessionName); len(sent) != 0 {
		t.Fatalf("typed %q to a harness that took its prompt at launch", sent)
	}
}

func TestAPromptAPasteCannotCarryGoesAsAFileAndOneLine(t *testing.T) {
	for _, prompt := range []string{"/review the diff\nthen fix it", "  !make test", "#keep this", "fix\tit", "end the paste \x1b[201~ here", strings.Repeat("long ", 7000)} {
		promptAsFile(t, prompt)
	}
}

func promptAsFile(t *testing.T, prompt string) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	core := g.desks.core("t1")
	var mu sync.Mutex
	var wrote []herdr.ExecReq
	core.SetExec(func(_ context.Context, q herdr.ExecReq) herdr.ExecResult {
		mu.Lock()
		defer mu.Unlock()
		wrote = append(wrote, q)
		return herdrtest.Exit(0, "")
	})
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, prompt), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{runner.PromptFileLine}) {
		t.Fatalf("typed %q, want only the line naming the prompt's file", sent)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(wrote) != 1 || !slices.ContainsFunc(wrote[0].Argv, func(a string) bool { return a == runner.PromptFile }) || wrote[0].Env["MOOR_PROMPT"] != prompt {
		t.Fatalf("wrote %+v, want the prompt in %s", wrote, runner.PromptFile)
	}
}

// A runner that dies while it writes the prompt's file leaves the prompt held: the start sent again types it.
func TestARunnerThatDiesWritingThePromptsFileStillTypesItAfterTheStartIsSentAgain(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	core := g.desks.core("t1")
	writing := make(chan struct{}, 1)
	core.SetExec(func(ctx context.Context, _ herdr.ExecReq) herdr.ExecResult {
		select {
		case writing <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return herdrtest.Exit(1, "")
	})
	prompt := "fix\tthe build"
	go func() { _ = call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, prompt), nil) }()
	select {
	case <-writing:
	case <-g.ctx.Done():
		t.Fatal("the prompt's file was never written")
	}
	stop()
	core.SetExec(func(context.Context, herdr.ExecReq) herdr.ExecResult { return herdrtest.Exit(0, "") })
	s, stop = g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, prompt), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{runner.PromptFileLine}) {
		t.Fatalf("after the runner died writing the prompt's file, typed %q, want the prompt's line once", sent)
	}
}

// A start sent again after the prompt was typed, as after a runner restart, types it no more.
func TestAStartSentAgainAfterThePromptWasTypedTypesItNoMore(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	stop()
	s, stop = g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	if sent := g.desks.core("t1").Sent(sessionName); !slices.Equal(sent, []string{"fix the build"}) {
		t.Fatalf("typed %q, want the prompt once", sent)
	}
}

// A pull request body's CRLF line ends are ordinary text: the prompt is pasted with LF ends, not put in a file.
func TestAPromptWithCRLFLineEndsIsPastedWithLFEnds(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	wrote := make(chan string, 1)
	g.desks.core("t1").SetExec(func(_ context.Context, q herdr.ExecReq) herdr.ExecResult {
		wrote <- q.Env["MOOR_PROMPT"]
		return herdrtest.Exit(0, "")
	})
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix\r\nthe build\r\n"), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	if sent := g.desks.core("t1").Sent(sessionName); !slices.Equal(sent, []string{"fix\nthe build\n"}) {
		t.Fatalf("typed %q, want the prompt with LF line ends", sent)
	}
	if got := <-wrote; got != "fix\r\nthe build\r\n" {
		t.Fatalf("%s holds %q, want the prompt as given", runner.PromptFile, got)
	}
}

// A slow fetch of the skills runs before the harness: the deadline counts from the launch the wrapper labels, so the
// prompt is never typed into the wrapper's shell.
func TestThePromptsDeadlineCountsFromTheHarnessLaunchNotTheSessionStart(t *testing.T) {
	g := newRig(t)
	g.promptWait = 50 * time.Millisecond
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	time.Sleep(10 * g.promptWait)
	core := g.desks.core("t1")
	if sent := core.Sent(sessionName); len(sent) != 0 {
		t.Fatalf("typed %q before the wrapper launched the harness", sent)
	}
	core.Label(sessionName, runner.LaunchLabel, "L1")
	await(t, g.ctx, lines, "the late line", noteIs("t1", domain.NoteText(domain.PhasePrompt, runner.ToolsLate)))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build"}) {
		t.Fatalf("typed %q at the launch's deadline, want the prompt once", sent)
	}
}

// Every later launch of the task's harness, a fresh one or one that took up its conversation, gets one fixed line in
// place of the prompt, after its tools are listed, with a person's line held meanwhile after it. A runner restart keeps
// what was typed.
func TestALaterLaunchOfTheTasksHarnessGetsTheRestartLineOnce(t *testing.T) {
	g := newRig(t)
	g.promptWait = time.Hour
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	stop()
	s, stop = g.startFake()
	defer stop()
	lines = watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 1, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	core := g.desks.core("t1")
	core.Label(sessionName, runner.LaunchLabel, "L2")
	core.SetStatus(sessionName, wire.SessionWorking, "")
	await(t, g.ctx, lines, "the relaunch working", sessionIs("t1", wire.SessionWorking))
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, &held); err != nil || !held.Held {
		t.Fatalf("a person's line before the relaunched harness listed the tools is held: %+v %v", held, err)
	}
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the restart line noted", noteIs("t1", domain.NoteText(domain.PhasePrompt, runner.RestartNote)))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build", runner.RestartLine + "\n\nand add a test"}) {
		t.Fatalf("typed %q, want the prompt, then on the later launch the restart line and the held line in one prompt", sent)
	}
}

// The wrapper's launch label is the agent's to change too: one it clears holds a person's line no longer than before.
func TestALaunchLabelClearedFromInsideTheDeskHoldsNoPersonsLine(t *testing.T) {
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
	core := g.desks.core("t1")
	core.Label(sessionName, runner.LaunchLabel, "")
	core.SetStatus(sessionName, wire.SessionIdle, "")
	await(t, g.ctx, lines, "the agent idle", sessionIs("t1", wire.SessionIdle))
	var typed wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, &typed); err != nil || typed.Held {
		t.Fatalf("a person's line after the agent cleared its launch label: %+v %v, want it typed", typed, err)
	}
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build", "and add a test"}) {
		t.Fatalf("typed %q, want the prompt and then the person's line", sent)
	}
}

// A person's line to a task whose harness exited is refused, as it was before prompts were typed, not held for nothing.
func TestALineToATypedTaskWhoseHarnessExitedIsRefused(t *testing.T) {
	g := newRig(t)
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
	g.desks.core("t1").Exit(sessionName, 0)
	await(t, g.ctx, lines, "the session finished", sessionIs("t1", wire.SessionFinished))
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, &held); err == nil || !strings.Contains(err.Error(), "finished") {
		t.Fatalf("a line to a harness that exited: %+v %v, want the session's refusal", held, err)
	}
}

// released removes the task's containers and its desk, as a release does, so its next start meets a new desk.
func released(t *testing.T, g *rig, s *link.Session, lines <-chan wire.TaskWatchLine) {
	t.Helper()
	if err := call(g.ctx, s, wire.KindTaskRelease, wire.TaskRelease{Task: "t1"}, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the box removed", partIs("t1", "box", runner.Removed))
	g.desks.mu.Lock()
	delete(g.desks.cores, "t1")
	g.desks.mu.Unlock()
}

// A task whose containers were removed and that starts again meets its new session as a first start does: the prompt,
// then the lines held for it, and the prompt's own note, never the restart line of a later launch.
func TestATaskStartedAgainAfterItsContainersWereRemovedGetsThePromptAgain(t *testing.T) {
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

	if err := call(g.ctx, s, wire.KindTaskStart, typedStart("t1", 2, "fix the build"), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the second run live", func(l wire.TaskWatchLine) bool { return sessionIs("t1", "live")(l) && l.Run == 2 })
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, &held); err != nil || !held.Held {
		t.Fatalf("a person's line before the second run listed the tools is held: %+v %v", held, err)
	}
	core := g.desks.core("t1")
	if sent := core.Sent(sessionName); len(sent) != 0 {
		t.Fatalf("the second run was typed %q before its harness listed the tools", sent)
	}
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the second run's prompt noted", func(l wire.TaskWatchLine) bool { return noteIs("t1", domain.PhasePrompt)(l) && l.Run == 2 })
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build\n\nand add a test"}) {
		t.Fatalf("the second run got %q, want the prompt and then the held line, in one prompt", sent)
	}
}
