package main

import (
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

func (g *rig) sentWithin(wait time.Duration) []string {
	for end := time.Now().Add(wait); time.Now().Before(end) && len(g.desks.core("t1").Sent(sessionName)) == 0; {
		time.Sleep(10 * time.Millisecond)
	}
	return g.desks.core("t1").Sent(sessionName)
}

// A desk stopped before its launch was typed the prompt still owes it: the revived launch is typed it, once.
func TestARevivedLaunchIsTypedThePromptItsStoppedDeskNeverGot(t *testing.T) {
	g := newRig(t)
	g.promptWait = time.Hour
	start := typedStart("t1", 1, "fix the build")
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	g.reboot(t, "t1")
	if err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil); err != nil {
		t.Fatalf("revive: %v", err)
	}
	await(t, g.ctx, lines, "the session live again", sessionIs("t1", "live"))
	for range 2 {
		if err := listTools(g, s, "L2"); err != nil {
			t.Fatal(err)
		}
	}
	if sent := g.sentWithin(2 * time.Second); !slices.Equal(sent, []string{"fix the build"}) {
		t.Fatalf("the revived launch was typed %q, want the prompt once", sent)
	}
}

// A line held while a revived launch waits for its tools goes in once they are listed, as it would to any launch.
func TestALineHeldForARevivedLaunchGoesInOnceItsToolsAreListed(t *testing.T) {
	g := newRig(t)
	g.promptWait = time.Hour
	start := typedStart("t1", 1, "fix the build")
	s, stop := g.startFake()
	defer stop()
	lines := typedAndListed(t, g, s, start)
	g.reboot(t, "t1")
	if err := call(g.ctx, s, wire.KindTaskStart, revived(start), nil); err != nil {
		t.Fatalf("revive: %v", err)
	}
	await(t, g.ctx, lines, "the session live again", sessionIs("t1", "live"))
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, &held); err != nil || !held.Held {
		t.Fatalf("a line before the revived launch's tools: %+v %v, want it held", held, err)
	}
	if err := listTools(g, s, "L2"); err != nil {
		t.Fatal(err)
	}
	if sent := g.sentWithin(2 * time.Second); !slices.Equal(sent, []string{"and add a test"}) {
		t.Fatalf("the revived launch was typed %q, want the held line once", sent)
	}
}
