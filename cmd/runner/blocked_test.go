package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

func TestALineForABlockedAgentWaitsForItAndTheWatchShowsItsScreen(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	core.Print(sessionName, "Make auto mode your default permission mode?\n❯ Yes\n  No, keep bypass permissions\n")
	core.SetStatus(sessionName, wire.SessionBlocked, "dialog open")
	if l := await(t, g.ctx, lines, "the agent blocked", sessionIs("t1", wire.SessionBlocked)); !strings.Contains(l.Text, "No, keep bypass permissions") {
		t.Fatalf("blocked line %+v, want the screen's last lines as its text", l)
	}
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "review your result"}, &held); err != nil || !held.Held {
		t.Fatalf("a line for a blocked agent is held, not refused: %+v %v", held, err)
	}
	if sent := core.Sent(sessionName); slices.Contains(sent, "review your result") {
		t.Fatalf("typed into the dialog: %q", sent)
	}
	core.SetStatus(sessionName, wire.SessionIdle, "")
	await(t, g.ctx, lines, "the agent ready", sessionIs("t1", wire.SessionIdle))
	if sent := core.Sent(sessionName); !slices.Contains(sent, "review your result") {
		t.Fatalf("the held line was not typed once the agent was ready: %q", sent)
	}
	var typed wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, &typed); err != nil || typed.Held {
		t.Fatalf("a line for a ready agent: %+v %v", typed, err)
	}
	if sent := core.Sent(sessionName); !slices.Contains(sent, "and add a test") {
		t.Fatalf("a ready agent did not get the line at once: %q", sent)
	}
}

func TestALineHeldForABlockedAgentOutlivesARunnerRestart(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	core.SetStatus(sessionName, wire.SessionBlocked, "dialog open")
	await(t, g.ctx, lines, "the agent blocked", sessionIs("t1", wire.SessionBlocked))
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "review your result"}, nil); err != nil {
		t.Fatal(err)
	}
	stop()

	s, stop = g.startFake()
	lines = watch(t, g.ctx, s)
	await(t, g.ctx, lines, "the blocked agent adopted", sessionIs("t1", wire.SessionBlocked))
	core.SetStatus(sessionName, wire.SessionIdle, "")
	await(t, g.ctx, lines, "the agent ready", sessionIs("t1", wire.SessionIdle))
	if sent := core.Sent(sessionName); !slices.Contains(sent, "review your result") {
		t.Fatalf("the line held before the restart was not typed after it: %q", sent)
	}
	stop()

	s, stop = g.startFake()
	defer stop()
	lines = watch(t, g.ctx, s)
	core.SetStatus(sessionName, wire.SessionWorking, "")
	core.SetStatus(sessionName, wire.SessionIdle, "")
	await(t, g.ctx, lines, "the agent ready again", func(l wire.TaskWatchLine) bool { return sessionIs("t1", wire.SessionIdle)(l) && l.Turn > 0 })
	if n := countOf(core.Sent(sessionName), "review your result"); n != 1 {
		t.Fatalf("the held line was typed %d times across restarts", n)
	}
}

func countOf(all []string, s string) int {
	n := 0
	for _, a := range all {
		if a == s {
			n++
		}
	}
	return n
}
