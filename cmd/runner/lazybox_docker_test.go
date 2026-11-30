package main

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/wire"
)

func TestARealLazyTaskRunsWithNoBoxUntilABoxStartAndEndsCleanly(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 4*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	lines := watch(t, g.ctx, s)
	start := h.start
	start.LazyBox = true
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live in the desk", sessionIs("t1", "live"))
	deskOnly(t, g, s, prefix)
	var first wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: specOf(start)}, &first); err != nil || !first.Created {
		t.Fatalf("the first Box start answered %+v, %v", first, err)
	}
	if n := len(running(t, prefix)); n != len(partNames) {
		t.Fatalf("%d containers running after the Box start, want %d", n, len(partNames))
	}
	var again wire.BoxStartReply
	if err := call(g.ctx, s, wire.KindBoxStart, wire.BoxStart{Fence: start.Fence, Spec: specOf(start)}, &again); err != nil || again.Created || again.Started {
		t.Fatalf("a second Box start answered %+v, %v, want the running Box as it is", again, err)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}

// deskOnly fails the test unless the desk parts run, no Box exists, and the listing shows no part down.
func deskOnly(t *testing.T, g *rig, s *link.Session, prefix string) {
	t.Helper()
	if n := len(running(t, prefix)); n != len(deskPartNames) {
		t.Fatalf("%d containers running after a lazy start, want the %d desk parts", n, len(deskPartNames))
	}
	if boxes := dockerLines(t, "ps", "-a", "-q", "--filter", "label=moor.product="+prefix, "--filter", "label=moor.part=box"); len(boxes) != 0 {
		t.Fatalf("a lazy start made a Box: %v", boxes)
	}
	var listed wire.TaskListReply
	if err := call(g.ctx, s, wire.KindTaskList, wire.TaskList{}, &listed); err != nil || len(listed.Tasks) != 1 {
		t.Fatalf("list: %+v, %v", listed, err)
	}
	for _, p := range listed.Tasks[0].Parts {
		if p.State != "running" {
			t.Fatalf("a task with no Box yet lists %s as %s, want every listed part running", p.Name, p.State)
		}
	}
}

func TestARealLazyTaskThatNeverHadABoxStopsCleanly(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 3*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	start := h.start
	start.LazyBox = true
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindBoxStop, wire.BoxStop{Fence: start.Fence}, nil); err != nil {
		t.Fatalf("stopping the Box of a task that has none: %v", err)
	}
	if err := call(g.ctx, s, wire.KindTaskStop, wire.TaskStop{Fence: start.Fence}, nil); err != nil {
		t.Fatal(err)
	}
	nothingLeft(t, prefix)
}
