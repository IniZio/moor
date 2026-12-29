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
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func (g *rig) setBox(t *testing.T, task, state string) {
	t.Helper()
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	held := g.host.tasks[task]
	held.Parts = slices.Clone(held.Parts)
	i := slices.IndexFunc(held.Parts, func(p runner.Part) bool { return p.Name == "box" })
	if i < 0 {
		t.Fatal("the task has no Box")
	}
	if state == "gone" {
		held.Parts = slices.Delete(held.Parts, i, i+1)
	} else {
		held.Parts[i].State = state
	}
	g.host.tasks[task] = held
}

// The agent's next Box command starts a stopped Box, so a revive leaves every Box as it found it.
func TestAReviveLeavesTheBoxAsItFoundIt(t *testing.T) {
	for _, found := range []string{"exited", "gone", "running"} {
		t.Run(found, func(t *testing.T) {
			want := allRunning(deskPartNames)
			if found != "gone" {
				want = slices.Sorted(slices.Values(append(want, "box "+found)))
			}
			if got := reviveWithBox(t, found); !slices.Equal(got, want) {
				t.Fatalf("after a revive with the Box %s the parts are %q, want %q", found, got, want)
			}
		})
	}
}

func reviveWithBox(t *testing.T, found string) []string {
	t.Helper()
	g := newRig(t)
	start := startMsg("t1", 1, 1)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	g.reboot(t, "t1")
	g.setBox(t, "t1", found)
	if err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil); err != nil {
		t.Fatalf("revive with the Box %s: %v", found, err)
	}
	return g.partStates(t, "t1")
}

func reviveOn(t *testing.T, harness string, deskStopped bool) ([]string, map[string]string) {
	t.Helper()
	seen := reviveSeen(t, harness, deskStopped)
	return seen.sent, seen.wrote
}

type seenRevive struct {
	sent   []string
	wrote  map[string]string
	reply  wire.TaskStartReply
	listed *wire.Revived
}

func reviveSeen(t *testing.T, harness string, deskStopped bool) seenRevive {
	t.Helper()
	var seen seenRevive
	g := newRig(t)
	g.promptWait = time.Hour
	g.host.Put("/usr/local/lib/harness/fake", "#!/bin/bash.real\nexec fake\n")
	g.host.Put("/usr/local/lib/harness/fake.session", fakeSession)
	g.host.Put("/usr/local/lib/harness/plain", "#!/bin/bash.real\nexec plain\n")
	start := typedStart("t1", 1, "fix the build")
	start.Harness = harness
	s, stop := g.startFake()
	defer stop()
	lines := typedAndListed(t, g, s, start)
	if deskStopped {
		g.reboot(t, "t1")
	}
	next := g.desks.core("t1")
	if deskStopped {
		g.desks.mu.Lock()
		next = g.desks.stopped["t1"]
		g.desks.mu.Unlock()
	}
	before := len(next.Sent(sessionName))
	var mu sync.Mutex
	wrote := map[string]string{}
	next.SetExec(func(_ context.Context, q herdr.ExecReq) herdr.ExecResult {
		mu.Lock()
		defer mu.Unlock()
		wrote[q.Argv[len(q.Argv)-1]] = q.Env["MOOR_PROMPT"]
		return herdrtest.Exit(0, "")
	})
	rv := revived(start)
	rv.Handover = "# The conversation so far\n"
	if err := call(g.ctx, s, wire.KindTaskStart, rv, &seen.reply); err != nil {
		t.Fatalf("revive: %v", err)
	}
	seen.listed = listedRevived(t, g, s)
	if deskStopped {
		await(t, g.ctx, lines, "the session live again", sessionIs("t1", "live"))
	}
	if deskStopped {
		if err := listTools(g, s, "L2"); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && len(g.desks.core("t1").Sent(sessionName)) == before; {
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	seen.sent, seen.wrote = g.desks.core("t1").Sent(sessionName)[before:], maps.Clone(wrote)
	return seen
}

// A harness that keeps no session of its own lost its conversation with its stopped desk, so the revived launch is
// sent to the summary of it, as a reopen without a saved session is.
func TestARevivedHarnessThatKeepsNoSessionIsTypedTheLineToTheSummary(t *testing.T) {
	sent, wrote := reviveOn(t, "plain", true)
	if len(sent) != 1 || !strings.Contains(sent[0], runner.HandoverFile) {
		t.Fatalf("the revived launch was typed %q, want one line naming %s", sent, runner.HandoverFile)
	}
	if got := wrote[runner.HandoverFile]; got != "# The conversation so far\n" {
		t.Errorf("%s holds %q, want the summary the revive carried", runner.HandoverFile, got)
	}
}

// A harness that resumes its own session, or a desk that ran on, is typed nothing on a revive and given no summary.
func TestARevivedSessionThatGoesOnIsTypedNothing(t *testing.T) {
	for _, c := range []struct {
		name, harness string
		stopped       bool
	}{{"a harness that resumes its session", "fake", true}, {"a desk that ran on", "plain", false}} {
		t.Run(c.name, func(t *testing.T) {
			sent, wrote := reviveOn(t, c.harness, c.stopped)
			if len(sent) != 0 {
				t.Errorf("the revived launch was typed %q, want nothing", sent)
			}
			if got, ok := wrote[runner.HandoverFile]; ok {
				t.Errorf("the revive wrote %q to %s, want no summary", got, runner.HandoverFile)
			}
		})
	}
}

func TestARevivedHarnessGivenASummaryTakesTheLineToItAtLaunch(t *testing.T) {
	s := revived(startMsg("t1", 1, 1))
	s.Handover = "# The conversation so far\n"
	if got := sessionEnv(s)["TASK_PROMPT"]; !strings.Contains(got, runner.HandoverFile) {
		t.Fatalf("a revived launch with a summary gets TASK_PROMPT %q, want the line naming %s", got, runner.HandoverFile)
	}
}

func TestARevivesReplyAndListSayTheSummaryOnlyWhenTheAgentWasGivenIt(t *testing.T) {
	for _, c := range []struct {
		name, harness  string
		stopped, given bool
	}{{"a harness that keeps no session", "plain", true, true}, {"a harness that resumes its session", "fake", true, false}, {"a desk that ran on", "plain", false, false}} {
		t.Run(c.name, func(t *testing.T) {
			seen := reviveSeen(t, c.harness, c.stopped)
			if seen.reply.Summary != c.given {
				t.Errorf("the reply says summary %v, want %v", seen.reply.Summary, c.given)
			}
			if seen.listed == nil || seen.listed.Summary != c.given || seen.listed.At.IsZero() {
				t.Errorf("the launch is listed revived %+v, want a revive with summary %v", seen.listed, c.given)
			}
		})
	}
}

func listedRevived(t *testing.T, g *rig, s *link.Session) *wire.Revived {
	t.Helper()
	var listed wire.TaskListReply
	if err := call(g.ctx, s, wire.KindTaskList, wire.TaskList{}, &listed); err != nil || len(listed.Tasks) != 1 {
		t.Fatalf("list after the revive: %+v, %v", listed, err)
	}
	return listed.Tasks[0].Revived
}
