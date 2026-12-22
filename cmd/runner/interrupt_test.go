package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func phaseIs(task, phase string) func(wire.TaskWatchLine) bool {
	return func(l wire.TaskWatchLine) bool {
		p, _ := domain.NotePhase(l.Text)
		return l.Task == task && l.Part == wire.NotePart && p == phase
	}
}

// cutMidStart starts a runner, sends the start and ends the runner as a restart would once begun says the start got there.
func (g *rig) cutMidStart(msg wire.TaskStart, begun <-chan struct{}) {
	g.t.Helper()
	s, stop := g.startFake()
	cut := make(chan error, 1)
	go func() { cut <- call(g.ctx, s, wire.KindTaskStart, msg, nil) }()
	<-begun
	stop()
	if err := <-cut; err == nil {
		g.t.Fatal("a start cut by the runner's end answered as done")
	}
}

func TestARunnerRestartDuringTheCheckoutCarriesTheStartOnAndSaysSo(t *testing.T) {
	g := newRig(t)
	g.host.checkoutGate, g.host.checkoutBegun = make(chan struct{}), make(chan struct{}, 1)
	g.cutMidStart(setupStart("t1"), g.host.checkoutBegun)
	close(g.host.checkoutGate)

	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil); err != nil {
		t.Fatalf("the start sent again after the restart: %v", err)
	}
	await(t, g.ctx, lines, "the note that the start carried on", phaseIs("t1", domain.PhaseResumed))
	await(t, g.ctx, lines, "the setup line run", phaseIs("t1", domain.PhaseSetup))
	if g.host.ups != 1 || len(g.desks.core("t1").Terminals()) != 1 {
		t.Fatalf("%d ups and %d sessions, want one of each", g.host.ups, len(g.desks.core("t1").Terminals()))
	}
}

func TestARunnerRestartDuringTheSetupLineCarriesTheStartOnAndRunsTheLineOnce(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 2)
	g.host.setupOut = "installed 41 packages"
	g.cutMidStart(setupStart("t1"), g.host.setupBegun)
	close(g.host.setupGate)

	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil); err != nil {
		t.Fatalf("the start sent again after the restart: %v", err)
	}
	await(t, g.ctx, lines, "the note that the start carried on", phaseIs("t1", domain.PhaseResumed))
	await(t, g.ctx, lines, "the setup line run", noteIs("t1", domain.NoteText(domain.PhaseSetup, "make setup\ninstalled 41 packages")))
	if n := g.host.ranSetups(); n != 1 {
		t.Fatalf("the setup line ended %d times, want once", n)
	}
}

func TestARepeatedStartOnTheSameRunnerSaysNothingOfARestart(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	for range 2 {
		if err := call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range g.notesOn(t, s) {
		if phaseIs("t1", domain.PhaseResumed)(n) {
			t.Fatalf("a start the same runner repeated got %q", n.Text)
		}
	}
}

func TestASecondRunnerRestartMidStartFailsTheStartWithTheReason(t *testing.T) {
	g := newRig(t)
	g.host.checkoutGate, g.host.checkoutBegun = make(chan struct{}), make(chan struct{}, 1)
	g.cutMidStart(setupStart("t1"), g.host.checkoutBegun)
	g.cutMidStart(setupStart("t1"), g.host.checkoutBegun)
	close(g.host.checkoutGate)

	s, stop := g.startFake()
	defer stop()
	err := call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil)
	if !errors.Is(err, &wire.Error{Code: wire.CodeRefused}) || !strings.Contains(err.Error(), "restarted twice") {
		t.Fatalf("a start cut short by a second restart: %v", err)
	}
	if n := len(g.desks.core("t1").Terminals()); n != 0 {
		t.Fatalf("the refused start began %d sessions", n)
	}
}

// A start that comes once an update swapped the build, while the runner waits to restart into it, is refused as busy,
// which the portal sends again on the next link.
func TestAStartAfterAnUpdateSwappedTheBuildIsRefusedAsBusy(t *testing.T) {
	g := newRig(t)
	up := installedAt(t, "1.0.0-nightly.1")
	rel := newRelease(t, "1.0.0-nightly.2")
	s, done := g.startUpdating(up, g.host)
	st, err := s.Open(g.ctx, wire.KindUpdate, rel.update("1.0.0-nightly.2"), nil)
	if err != nil {
		t.Fatalf("the update: %v", err)
	}
	ctx, cancel := context.WithTimeout(g.ctx, 2*time.Second)
	defer cancel()
	if err := call(ctx, s, wire.KindTaskStart, startMsg("t2", 1, 1), nil); !errors.Is(err, &wire.Error{Code: wire.CodeBusy}) {
		t.Fatalf("a start after the update swapped the build: %v", err)
	}
	_ = st.Close()
	if err := ended(t, g.ctx, done); !errors.Is(err, runner.ErrUpdated) {
		t.Fatalf("the runner ended with %v, want it updated", err)
	}
	if held, _ := g.host.List(g.ctx); len(held) != 0 {
		t.Fatalf("the host holds %+v, want nothing started", held)
	}
}
