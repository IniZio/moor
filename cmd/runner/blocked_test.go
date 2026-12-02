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
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "review your result"}, nil); err != nil {
		t.Fatalf("a line for a blocked agent is held, not refused: %v", err)
	}
	if sent := core.Sent(sessionName); slices.Contains(sent, "review your result") {
		t.Fatalf("typed into the dialog: %q", sent)
	}
	core.SetStatus(sessionName, wire.SessionIdle, "")
	await(t, g.ctx, lines, "the agent ready", sessionIs("t1", wire.SessionIdle))
	if sent := core.Sent(sessionName); !slices.Contains(sent, "review your result") {
		t.Fatalf("the held line was not typed once the agent was ready: %q", sent)
	}
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test"}, nil); err != nil {
		t.Fatal(err)
	}
	if sent := core.Sent(sessionName); !slices.Contains(sent, "and add a test") {
		t.Fatalf("a ready agent did not get the line at once: %q", sent)
	}
}
