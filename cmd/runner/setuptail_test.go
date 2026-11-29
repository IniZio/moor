package main

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func setupStart(task string) wire.TaskStart {
	msg := startMsg(task, 1, 1)
	msg.Setup = "make setup"
	return msg
}

func TestTheCheckoutNoteIsToldWhenTheCheckoutEndsAndTheSetupLineShowsAsRunning(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 1)
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	done := make(chan error, 1)
	go func() { done <- call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil) }()
	<-g.host.setupBegun
	await(t, g.ctx, lines, "the checkout note while the setup line runs", noteIs("t1", domain.NoteText(domain.PhaseCheckout, "main at "+fakeCommit)))
	await(t, g.ctx, lines, "the setup line as running", noteIs("t1", domain.NoteText(domain.PhaseSetupRunning, "make setup")))
	select {
	case err := <-done:
		t.Fatalf("the start answered while its setup line was held: %v", err)
	default:
	}
	close(g.host.setupGate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestASetupLineTellsItsOutputSoFarAndAWatchOpenedMidwayGetsOnlyTheNewestTail(t *testing.T) {
	g := newRig(t)
	g.host.setupTails = []string{"installing 1 of 41", "installing 1 of 41\ninstalling 2 of 41"}
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 1)
	g.host.setupOut = "installed 41 packages"
	s, stop := g.startFake()
	defer stop()
	live := watch(t, g.ctx, s)
	done := make(chan error, 1)
	go func() { done <- call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil) }()
	<-g.host.setupBegun
	for _, tail := range g.host.setupTails {
		await(t, g.ctx, live, "the tail so far", noteIs("t1", domain.NoteText(domain.PhaseSetupRunning, "make setup\n"+tail)))
	}

	running := runningNotes(watch(t, g.ctx, s), 300*time.Millisecond)
	if want := domain.NoteText(domain.PhaseSetupRunning, "make setup\ninstalling 1 of 41\ninstalling 2 of 41"); len(running) != 1 || running[0] != want {
		t.Fatalf("a late watch got %q, want only %q", running, want)
	}

	close(g.host.setupGate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, live, "the setup note replacing the running one", noteIs("t1", domain.NoteText(domain.PhaseSetup, "make setup\ninstalled 41 packages")))
	for _, n := range g.notesOn(t, s) {
		if phase, _ := domain.NotePhase(n.Text); phase == domain.PhaseSetupRunning {
			t.Errorf("a watch after the setup line ended still got %q", n.Text)
		}
	}
}

func runningNotes(lines <-chan wire.TaskWatchLine, wait time.Duration) []string {
	var out []string
	timeout := time.After(wait)
	for {
		select {
		case l := <-lines:
			if phase, _ := domain.NotePhase(l.Text); l.Part == wire.NotePart && phase == domain.PhaseSetupRunning {
				out = append(out, l.Text)
			}
		case <-timeout:
			return out
		}
	}
}

func TestAStartSentAgainDuringALongSetupJoinsItAndRunsTheLineOnce(t *testing.T) {
	g := newRig(t)
	g.host.setupGate, g.host.setupBegun = make(chan struct{}), make(chan struct{}, 2)
	g.host.setupTails = []string{"installing 1 of 41"}
	g.host.setupOut = "installed 41 packages"
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	first, again := make(chan error, 1), make(chan error, 1)
	go func() { first <- call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil) }()
	<-g.host.setupBegun
	go func() { again <- call(g.ctx, s, wire.KindTaskStart, setupStart("t1"), nil) }()
	time.Sleep(100 * time.Millisecond)
	select {
	case err := <-again:
		t.Fatalf("the repeated start answered before the setup line ended: %v", err)
	default:
	}
	close(g.host.setupGate)
	for _, c := range []chan error{first, again} {
		if err := <-c; err != nil {
			t.Fatal(err)
		}
	}
	if n := g.host.ranSetups(); n != 1 {
		t.Fatalf("the setup line ran %d times, want once", n)
	}
	await(t, g.ctx, lines, "the setup note", noteIs("t1", domain.NoteText(domain.PhaseSetup, "make setup\ninstalled 41 packages")))
	var ran int
	for _, n := range g.notesOn(t, s) {
		if strings.HasPrefix(n.Text, domain.PhaseSetup+":") {
			ran++
		}
	}
	if ran != 1 {
		t.Errorf("a watch got %d setup notes, want one", ran)
	}
}
