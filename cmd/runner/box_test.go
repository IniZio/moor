package main

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func boxState(t *testing.T, g *rig, task string) string {
	t.Helper()
	held, err := g.host.List(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range held {
		for _, p := range h.Parts {
			if h.Fence.Task == task && p.Name == "box" {
				return p.State
			}
		}
	}
	return "not listed"
}

func stopBox(t *testing.T, g *rig, s *link.Session, f wire.Fence) {
	t.Helper()
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: f}, nil); err != nil {
		t.Fatalf("box.stop: %v", err)
	}
}

func startBox(t *testing.T, g *rig, s *link.Session, f wire.Fence) bool {
	t.Helper()
	var started wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: f}, &started); err != nil {
		t.Fatalf("box.start: %v", err)
	}
	return started.Started
}

func TestABoxStopsKeepingItsTaskAndStartsAgainOnce(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 2, 1), nil); err != nil {
		t.Fatal(err)
	}
	f := wire.Fence{Task: "t1", Run: 2, Gen: 1}
	stopBox(t, g, s, f)
	stopBox(t, g, s, f)
	if got := boxState(t, g, "t1"); got != "exited" {
		t.Fatalf("after the stop the Box is %s, want exited and still listed under its task", got)
	}
	var listed wire.TaskListReply
	if err := call(g.ctx, s, wire.KindTaskList, wire.TaskList{}, &listed); err != nil || len(listed.Tasks) != 1 || listed.Tasks[0].Task != "t1" {
		t.Fatalf("a stopped Box's task lists as %+v, %v", listed.Tasks, err)
	}
	if !startBox(t, g, s, f) || boxState(t, g, "t1") != "running" {
		t.Fatalf("starting a stopped Box left it %s", boxState(t, g, "t1"))
	}
	if startBox(t, g, s, f) {
		t.Fatal("starting a running Box said it started it, want a no-op")
	}
	if n := g.host.boxFlips(); n != 2 {
		t.Errorf("the host stopped or started the Box %d times, want one stop and one start", n)
	}
}

func TestABoxOpOfAnOlderLaunchOrAnUnknownTaskChangesNothing(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 2, 1), nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: wire.Fence{Task: "t1", Run: 1, Gen: 1}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := boxState(t, g, "t1"); got != "running" {
		t.Fatalf("a stop of an older launch left the Box %s", got)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: wire.Fence{Task: "nope", Run: 1}}, nil); err != nil {
		t.Fatalf("a stop for a task the host does not have succeeds: %v", err)
	}
	err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: wire.Fence{Task: "nope", Run: 1}}, nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		t.Fatalf("a start for a task the host does not have answered %v, want refused", err)
	}
}

func TestAWokenBoxWhoseMemoryGuardIsOffSaysWhyOnItsTask(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 2, 1), nil); err != nil {
		t.Fatal(err)
	}
	lines := watch(t, g.ctx, s)
	f := wire.Fence{Task: "t1", Run: 2, Gen: 1}
	stopBox(t, g, s, f)
	if !startBox(t, g, s, f) {
		t.Fatal("the wake did not start the Box")
	}
	await(t, g.ctx, lines, "the memory guard row of the wake", noteIs("t1", domain.NoteText(domain.PhaseMemory, wakeGuardOff)))
}
