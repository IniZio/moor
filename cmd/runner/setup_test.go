package main

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func TestATaskWithASetupLineRunsItAfterTheCheckoutAndKeepsItsOutputAsANote(t *testing.T) {
	g := newRig(t)
	g.host.setupOut = "installed 41 packages\nready"
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	msg := startMsg("t1", 1, 1)
	msg.Setup = "make setup"
	if err := call(g.ctx, s, wire.KindTaskStart, msg, nil); err != nil {
		t.Fatal(err)
	}
	if got := g.host.askedSetups(); len(got) != 1 || got[0] != (runner.Setup{Task: "t1", Line: "make setup"}) {
		t.Fatalf("setups %+v, want the one line", got)
	}
	if got := g.host.asked(); len(got) != 1 {
		t.Fatalf("checkouts %+v", got)
	}
	await(t, g.ctx, lines, "the setup note with the output", noteIs("t1", domain.NoteText(domain.PhaseSetup, "make setup\ninstalled 41 packages\nready")))
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
}

func TestTheSetupNoteSitsBetweenTheCheckoutAndThePromptNotes(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	msg := startMsg("t1", 1, 1)
	msg.Setup = "make setup"
	if err := call(g.ctx, s, wire.KindTaskStart, msg, nil); err != nil {
		t.Fatal(err)
	}
	var phases []string
	for _, n := range g.notesOn(t, s) {
		phase, _ := domain.NotePhase(n.Text)
		phases = append(phases, phase)
	}
	if want := []string{domain.PhaseDesk, domain.PhaseBox, domain.PhaseCheckout, domain.PhaseSetup, domain.PhasePrompt}; strings.Join(phases, ",") != strings.Join(want, ",") {
		t.Fatalf("notes %v, want %v", phases, want)
	}
}

func TestATaskWithNoSetupLineRunsNoSetup(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	if got := g.host.askedSetups(); len(got) != 0 {
		t.Fatalf("setups %+v, want none", got)
	}
}

func TestAFailedSetupFailsTheStartWithTheOutputTailAndStartsNoSession(t *testing.T) {
	g := newRig(t)
	g.host.failSetup = "make: *** [setup] Error 1"
	s, stop := g.startFake()
	defer stop()
	msg := startMsg("t1", 1, 1)
	msg.Setup = "make setup"
	err := call(g.ctx, s, wire.KindTaskStart, msg, nil)
	if err == nil || !strings.Contains(err.Error(), "set up github.com/example-org/shop-web with make setup: "+g.host.failSetup) {
		t.Fatalf("the start answered %v", err)
	}
	if terms := g.desks.core("t1").Terminals(); len(terms) != 0 {
		t.Fatalf("a session started after the failed setup: %+v", terms)
	}
}

func TestAFailedCheckoutRunsNoSetup(t *testing.T) {
	g := newRig(t)
	g.host.failCheckout = "fatal: unable to access the repository"
	s, stop := g.startFake()
	defer stop()
	msg := startMsg("t1", 1, 1)
	msg.Setup = "make setup"
	if err := call(g.ctx, s, wire.KindTaskStart, msg, nil); err == nil {
		t.Fatal("the start worked")
	}
	if got := g.host.askedSetups(); len(got) != 0 {
		t.Fatalf("setups %+v after a failed checkout", got)
	}
}

func TestAStartSentAgainAfterItsSetupFailedAnswersTheSameFailureAndRunsNothingAgain(t *testing.T) {
	g := newRig(t)
	g.host.failSetup = "make: *** [setup] Error 1"
	s, stop := g.startFake()
	defer stop()
	msg := startMsg("t1", 1, 1)
	msg.Setup = "make setup"
	first := call(g.ctx, s, wire.KindTaskStart, msg, nil)
	g.host.failSetup = ""
	again := call(g.ctx, s, wire.KindTaskStart, msg, nil)
	if first == nil || again == nil || again.Error() != first.Error() {
		t.Fatalf("the start answered %v, then %v, want the same failure twice", first, again)
	}
	if got := g.host.askedSetups(); len(got) != 1 {
		t.Fatalf("setups %+v, want the one that failed", got)
	}
	if terms := g.desks.core("t1").Terminals(); len(terms) != 0 {
		t.Fatalf("a session started after the failed setup: %+v", terms)
	}
}
