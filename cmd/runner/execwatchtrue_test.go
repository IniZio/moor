package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// TestOneLookASecondWatchesEveryCommandOfABox runs three commands past their calls and counts the host's looks: the
// Box's are one listing a second, none for one exec, and none once the Box stopped.
func TestOneLookASecondWatchesEveryCommandOfABox(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	ns := []int{outlive(t, g, s, start, "make e2e"), outlive(t, g, s, start, "make lint"), outlive(t, g, s, start, "make build")}
	awaitExecs(t, g.ctx, lines, execIs("web", ns[0], wire.ExecRunning), execIs("web", ns[1], wire.ExecRunning), execIs("web", ns[2], wire.ExecRunning))
	execs, boxes := g.host.looks()
	time.Sleep(2500 * time.Millisecond)
	execsAfter, boxesAfter := g.host.looks()
	if execsAfter != execs || boxesAfter-boxes < 1 || boxesAfter-boxes > 4 {
		t.Fatalf("2.5 s of watching three commands looked at %d execs and %d Boxes, want none and about 3", execsAfter-execs, boxesAfter-boxes)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	awaitExecs(t, g.ctx, lines, execIs("web", ns[0], wire.ExecGone), execIs("web", ns[1], wire.ExecGone), execIs("web", ns[2], wire.ExecGone))
	time.Sleep(100 * time.Millisecond)
	_, boxes = g.host.looks()
	time.Sleep(quiet)
	if _, after := g.host.looks(); after != boxes {
		t.Fatalf("the stopped Box was looked at %d more times", after-boxes)
	}
}

// TestAKillThatOutlivesItsGraceIsToldKilled kills a command no wait ever saw running and no signal stops: the kill
// answers it running, and its end is told killed.
func TestAKillThatOutlivesItsGraceIsToldKilled(t *testing.T) {
	g, s, start, stop := namedTask(t)
	defer stop()
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	started, err := execIn(g, s, start, "web", "make e2e")
	if err != nil {
		t.Fatal(err)
	}
	g.host.stubbornExec("web", started.N)
	if got, err := killExec(g.ctx, s, start, "web", started.N); err != nil || got.Ended || got.Gone {
		t.Fatalf("the kill answered %+v, %v, want the command running", got, err)
	}
	await(t, g.ctx, lines, "exec 1 running", execIs("web", started.N, wire.ExecRunning))
	g.host.endExec("web", started.N, 137, nil)
	if l := await(t, g.ctx, lines, "exec 1's end", func(l wire.TaskWatchLine) bool { return l.Part == wire.ExecPart && l.State != wire.ExecRunning }); l.State != wire.ExecKilled || l.Code != 137 {
		t.Fatalf("the end was told %+v, want killed with 137", l)
	}
}

// lockedLog is a runner's log a test reads while the runner writes it.
type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, _ := l.b.Write(p)
	return n, nil
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestAGarbageKeptRecordFallsBackToTheShare ends a command while no runner runs and spoils what HeldDir kept: the
// runner that starts warns once naming the task, and tells the end the share shows.
func TestAGarbageKeptRecordFallsBackToTheShare(t *testing.T) {
	g, s, start, stop := namedTask(t)
	if _, err := askNamed(g, s, start, "web", false); err != nil {
		stop()
		t.Fatal(err)
	}
	ended := outlive(t, g, s, start, "make e2e")
	runs := outlive(t, g, s, start, "make lint")
	stop()
	g.host.endExec("web", ended, 4, nil)
	if err := os.WriteFile(filepath.Join(g.heldDir, "t1.execs.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	logged := &lockedLog{}
	g.log = slog.New(slog.NewTextHandler(logged, nil))
	s, stop = g.startFake()
	defer stop()
	got := awaitExecs(t, g.ctx, watch(t, g.ctx, s), execIs("web", ended, wire.ExecEnded), execIs("web", runs, wire.ExecRunning))
	if got[0].Code != 4 {
		t.Fatalf("the missed end was told %+v, want code 4", got[0])
	}
	var warns []string
	for _, l := range strings.Split(logged.String(), "\n") {
		if strings.Contains(l, "level=WARN") && strings.Contains(l, "execs") {
			warns = append(warns, l)
		}
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "task=t1") {
		t.Fatalf("the runner warned %q, want one warning naming task t1", warns)
	}
}
