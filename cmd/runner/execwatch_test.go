package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/wire"
)

// quiet is how long a test watches for an exec line that must not come: longer than a watcher's poll.
const quiet = 1500 * time.Millisecond

func execIs(box string, n int, state string) func(wire.TaskWatchLine) bool {
	return func(l wire.TaskWatchLine) bool {
		return l.Part == wire.ExecPart && l.Exec != nil && *l.Exec == wire.WatchExec{Box: box, N: n} && l.State == state
	}
}

// noExecLine fails the test when an exec line that match takes arrives within quiet.
func noExecLine(t *testing.T, lines <-chan wire.TaskWatchLine, what string, match func(wire.TaskWatchLine) bool) {
	t.Helper()
	after := time.After(quiet)
	for {
		select {
		case l, ok := <-lines:
			if ok && l.Part == wire.ExecPart && match(l) {
				t.Fatalf("%s: got %+v", what, l)
			}
			if !ok {
				return
			}
		case <-after:
			return
		}
	}
}

func anyExec(wire.TaskWatchLine) bool { return true }

// awaitExecs reads lines until each of want was told, in any order, and gives the lines.
func awaitExecs(t *testing.T, ctx context.Context, lines <-chan wire.TaskWatchLine, want ...func(wire.TaskWatchLine) bool) []wire.TaskWatchLine {
	t.Helper()
	got := make([]wire.TaskWatchLine, len(want))
	seen := 0
	for seen < len(want) {
		l := await(t, ctx, lines, "the exec lines", func(l wire.TaskWatchLine) bool { return l.Part == wire.ExecPart })
		for i, m := range want {
			if got[i].Exec == nil && m(l) {
				got[i] = l
				seen++
			}
		}
	}
	return got
}

// outlive starts command in Box web and lets the call that waits for it answer while it runs, as box_exec does.
func outlive(t *testing.T, g *rig, s *link.Session, start wire.TaskStart, command string) int {
	t.Helper()
	started, err := execIn(g, s, start, "web", command)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := waitExec(g.ctx, s, start, "web", started.N, 0); err != nil || got.Ended || got.Gone {
		t.Fatalf("the call's wait answered %+v, %v, want the command running", got, err)
	}
	return started.N
}

func TestACommandThatOutlivesItsCallIsToldRunningThenItsEndOnceWhileAWaitRaces(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	n := outlive(t, g, s, start, "make e2e TOKEN=hunter2")
	running := await(t, g.ctx, lines, "exec 1 running", execIs("web", n, wire.ExecRunning))
	raced := make(chan wire.BoxExecResult, 1)
	go func() {
		got, _ := waitExec(g.ctx, s, start, "web", n, 30)
		raced <- got
	}()
	g.host.endExec("web", n, 2, []byte("hunter2 printed\n"))
	end := await(t, g.ctx, lines, "exec 1 ended", execIs("web", n, wire.ExecEnded))
	if end.Code != 2 || end.Task != "t1" || end.Run != start.Run {
		t.Fatalf("the end was told %+v, want code 2 for the launch", end)
	}
	if got := <-raced; !got.Ended || got.ExitCode != 2 {
		t.Fatalf("the racing wait answered %+v", got)
	}
	holdNothingOf(t, running, end)
	noExecLine(t, lines, "a second line after the end", anyExec)
}

// holdNothingOf fails the test when a line holds a part of the command or its output.
func holdNothingOf(t *testing.T, ls ...wire.TaskWatchLine) {
	t.Helper()
	for _, l := range ls {
		b, err := json.Marshal(l)
		if err != nil || l.Text != "" || bytes.Contains(b, []byte("hunter2")) || bytes.Contains(b, []byte("make")) {
			t.Fatalf("an exec line holds %s, want nothing of the command or its output", b)
		}
	}
}

func TestAWaitThatSeesAnEndTheWatcherToldTellsNoSecond(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	late := outlive(t, g, s, start, "make lint")
	await(t, g.ctx, lines, "exec 1 running", execIs("web", late, wire.ExecRunning))
	g.host.endExec("web", late, 0, nil)
	await(t, g.ctx, lines, "exec 1 ended as its watcher saw", execIs("web", late, wire.ExecEnded))
	if got, err := waitExec(g.ctx, s, start, "web", late, 0); err != nil || !got.Ended {
		t.Fatalf("a wait after the watcher told the end answered %+v, %v", got, err)
	}
	noExecLine(t, lines, "a second end once a wait saw what the watcher told", anyExec)
}

func TestACommandThatEndsInsideItsCallIsNeverTold(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	if _, err := execIn(g, s, start, "web", "echo hi"); err != nil {
		t.Fatal(err)
	}
	g.host.endExec("web", 1, 0, []byte("hi\n"))
	if got, err := waitExec(g.ctx, s, start, "web", 1, 30); err != nil || !got.Ended {
		t.Fatalf("the call's wait answered %+v, %v", got, err)
	}
	noExecLine(t, lines, "a line for a command that ended in its call", anyExec)
}

func TestAKillOfACommandThatOutlivedItsCallIsToldKilled(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	n := outlive(t, g, s, start, "make e2e")
	await(t, g.ctx, lines, "exec 1 running", execIs("web", n, wire.ExecRunning))
	if _, err := killExec(g.ctx, s, start, "web", n); err != nil {
		t.Fatal(err)
	}
	killed := await(t, g.ctx, lines, "exec 1 killed", func(l wire.TaskWatchLine) bool { return l.Part == wire.ExecPart })
	if !execIs("web", n, wire.ExecKilled)(killed) || killed.Code != 143 {
		t.Fatalf("the kill was told %+v, want killed with 143", killed)
	}
	noExecLine(t, lines, "a second end after the kill", anyExec)
}

func TestACommandWhoseBoxRestartedOrWasRemovedIsToldGone(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	first := outlive(t, g, s, start, "make e2e")
	second := outlive(t, g, s, start, "make lint")
	awaitExecs(t, g.ctx, lines, execIs("web", first, wire.ExecRunning), execIs("web", second, wire.ExecRunning))
	g.host.loseExec("web", first)
	await(t, g.ctx, lines, "exec 1 gone with its Box's restart", execIs("web", first, wire.ExecGone))
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "exec 2 gone with its Box", execIs("web", second, wire.ExecGone))
}

// An end a watch sent may die with the link after its write, so every watch that opens gets each end again until the
// task is removed: the portal keeps one end per exec.
func TestAWatchThatOpensGetsTheRunningCommandsAndEveryEndAgain(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	first := outlive(t, g, s, start, "make e2e")
	second := outlive(t, g, s, start, "make lint")
	g.host.endExec("web", second, 3, nil)
	if got, err := waitExec(g.ctx, s, start, "web", second, 30); err != nil || !got.Ended {
		t.Fatalf("the wait answered %+v, %v", got, err)
	}
	opened := awaitExecs(t, g.ctx, watch(t, g.ctx, s), execIs("web", first, wire.ExecRunning), execIs("web", second, wire.ExecEnded))
	if opened[1].Code != 3 {
		t.Fatalf("the missed end was told %+v, want code 3", opened[1])
	}
	time.Sleep(100 * time.Millisecond) // the first watch's send of the end is done, as a link that drops after it
	again := awaitExecs(t, g.ctx, watch(t, g.ctx, s), execIs("web", first, wire.ExecRunning), execIs("web", second, wire.ExecEnded))
	if again[1].Code != 3 {
		t.Fatalf("the end was told again as %+v, want code 3", again[1])
	}
}

func TestARestartedRunnerWatchesTheRunningCommandsAndTellsAnEndItMissed(t *testing.T) {
	g, s, start, stop := namedTask(t)
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		stop()
		t.Fatal(err)
	}
	ended := outlive(t, g, s, start, "make e2e")
	runs := outlive(t, g, s, start, "make lint")
	cut, err := execIn(g, s, start, "web", "make build")
	if err != nil {
		stop()
		t.Fatal(err)
	}
	stop()
	g.host.endExec("web", ended, 0, []byte("ok\n"))
	s, stop = g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	awaitExecs(t, g.ctx, lines, execIs("web", ended, wire.ExecEnded), execIs("web", runs, wire.ExecRunning), execIs("web", cut.N, wire.ExecRunning))
	g.host.endExec("web", cut.N, 5, nil)
	if l := await(t, g.ctx, lines, "the cut exec's end", execIs("web", cut.N, wire.ExecEnded)); l.Code != 5 {
		t.Fatalf("the cut exec's end was told %+v, want code 5", l)
	}
}
