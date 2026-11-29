package main

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheStepsOfUpAreNotedAsTheyHappenNotAfterTheCheckout(t *testing.T) {
	g := newRig(t)
	g.host.upNotes = [][2]string{
		{domain.PhasePulled, "moor-fresh-box:rv in 12.3s"}, {domain.PhaseStarted, ""}, {domain.PhaseBox, ""}, {domain.PhaseDesk, "ignored"},
	}
	g.host.checkoutGate = make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	started := make(chan error, 1)
	go func() { started <- call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil) }()
	machine := string(g.portal.Agent().Runner)
	steps := []string{
		domain.NoteText(domain.PhasePulled, "moor-fresh-box:rv in 12.3s"), domain.PhaseStarted, domain.PhaseBox, domain.NoteText(domain.PhaseDesk, machine),
	}
	for _, want := range steps {
		await(t, g.ctx, lines, "the note "+want+" while the checkout waits", noteIs("t1", want))
	}
	close(g.host.checkoutGate)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the checkout note", noteIs("t1", domain.NoteText(domain.PhaseCheckout, "main at "+fakeCommit)))

	var got []string
	for _, l := range g.notesOn(t, s) {
		got = append(got, l.Text)
	}
	want := append(steps, domain.NoteText(domain.PhaseCheckout, "main at "+fakeCommit), domain.PhasePrompt)
	if len(got) != len(want) {
		t.Fatalf("a new watch got %q, want each note once, in order: %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("note %d is %q, want %q", i, got[i], want[i])
		}
	}
}
