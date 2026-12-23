package main

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestLinesTypedBeforeTheStartGoInAfterThePromptOnceTheToolsAreListed(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	start := typedStart("t1", 1, "fix the build")
	start.Held = []wire.HeldLine{{ID: "line-a", Text: "skip the legacy package"}}
	if err := call(g.ctx, s, wire.KindTaskStart, start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	if sent := core.Sent(sessionName); len(sent) != 0 {
		t.Fatalf("typed %q before the tools were listed", sent)
	}
	var again wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "skip the legacy package", ID: "line-a"}, &again); err != nil || !again.Held || again.Waits != domain.HeldStart {
		t.Fatalf("the same line sent again while the agent starts: %+v %v", again, err)
	}
	if err := listTools(g, s, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the line out", noteIs("t1", domain.NoteText(domain.PhaseLineOut, "line-a")))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"fix the build", "skip the legacy package"}) {
		t.Fatalf("typed %q, want the prompt then the held line once", sent)
	}
	var late wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "skip the legacy package", ID: "line-a"}, &late); err != nil || late.Held {
		t.Fatalf("a line that went in, sent again: %+v %v", late, err)
	}
	if n := countOf(core.Sent(sessionName), "skip the legacy package"); n != 1 {
		t.Fatalf("the held line was typed %d times", n)
	}
}

func TestALineHeldForADialogSaysSoAndIsNotedOnceItGoesIn(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	core.SetStatus(sessionName, wire.SessionBlocked, "dialog open")
	await(t, g.ctx, lines, "the agent blocked", sessionIs("t1", wire.SessionBlocked))
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "review your result", ID: "line-b"}, &held); err != nil || !held.Held || held.Waits != domain.HeldScreen {
		t.Fatalf("a line for a blocked agent: %+v %v", held, err)
	}
	core.SetStatus(sessionName, wire.SessionIdle, "")
	await(t, g.ctx, lines, "the line out", noteIs("t1", domain.NoteText(domain.PhaseLineOut, "line-b")))
	if sent := core.Sent(sessionName); !slices.Contains(sent, "review your result") {
		t.Fatalf("typed %q", sent)
	}
}

func TestALineSentWhileTheSessionStillStartsIsHeldAndGoesInOnceItTakesLines(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	core := g.desks.core("t1")
	core.Starting(sessionName)
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "skip the legacy package", ID: "line-c"}, &held); err != nil || !held.Held {
		t.Fatalf("a line for a session still starting: %+v %v", held, err)
	}
	var next wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "and add a test", ID: "line-d"}, &next); err != nil || !next.Held {
		t.Fatalf("a second line while the first is held: %+v %v", next, err)
	}
	if sent := core.Sent(sessionName); len(sent) != 0 {
		t.Fatalf("typed %q into a session still starting", sent)
	}
	core.Settle(sessionName)
	core.SetStatus(sessionName, wire.SessionWorking, "")
	await(t, g.ctx, lines, "the last line out", noteIs("t1", domain.NoteText(domain.PhaseLineOut, "line-d")))
	if sent := core.Sent(sessionName); !slices.Equal(sent, []string{"skip the legacy package", "and add a test"}) {
		t.Fatalf("typed %q, want the held lines once each, in order", sent)
	}
}
