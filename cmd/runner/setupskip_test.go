package main

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

var lockAtState = []domain.DepFile{{Path: "web/package-lock.json", Blob: "b1"}, {Path: "Makefile", Blob: "b2"}}

// warmSetupStart starts a task on a prepared state and gives the setups asked for and the setup note.
func warmSetupStart(t *testing.T, current bool, built *domain.SetupRecord, files []domain.DepFile) ([]runner.Setup, string) {
	t.Helper()
	g := newRig(t)
	g.host.setupOut = "installed 41 packages"
	g.host.inputs = runner.SetupInputs{Warm: "k1", Built: built, Files: files}
	s, stop := g.startFake()
	defer stop()
	msg := startMsg("t1", 1, 1)
	msg.Setup = "make setup"
	msg.Warm = &wire.WarmState{Key: "k1", Image: "moor-warm:3f9a2c", Volume: "moor-warm-3f9a2c", Commit: "8d1e04", Current: current}
	if err := call(g.ctx, s, wire.KindTaskStart, msg, nil); err != nil {
		t.Fatal(err)
	}
	for _, n := range g.notesOn(t, s) {
		if phase, detail := domain.NotePhase(n.Text); phase == domain.PhaseSetup {
			return g.host.askedSetups(), detail
		}
	}
	t.Fatal("no setup note")
	return nil, ""
}

func TestAStartOnACurrentStateWithTheSameInputsSkipsTheSetupLineAndSaysWhy(t *testing.T) {
	setups, note := warmSetupStart(t, true, &domain.SetupRecord{Line: "make setup", Files: lockAtState}, lockAtState)
	if len(setups) != 1 || setups[0].Skip != domain.SetupSkipped {
		t.Fatalf("setups %+v, want one that only puts the saved files back", setups)
	}
	if want := "make setup\nsetup skipped: " + domain.SetupSkipped; note != want {
		t.Errorf("note %q, want %q", note, want)
	}
}

func TestAStartRunsTheSetupLineAndSaysWhyWhenItCannotSkip(t *testing.T) {
	changed := []domain.DepFile{{Path: "web/package-lock.json", Blob: "b9"}, lockAtState[1]}
	patched := []domain.DepFile{{Path: "app/patches/react-native+0.74.0.patch", Blob: "p1"}}
	repatched := []domain.DepFile{{Path: "app/patches/react-native+0.74.0.patch", Blob: "p2"}}
	same := &domain.SetupRecord{Line: "make setup", Files: lockAtState}
	for _, c := range []struct {
		name    string
		current bool
		built   *domain.SetupRecord
		files   []domain.DepFile
		why     string
	}{
		{"a changed lockfile", true, same, changed, "web/package-lock.json differs from the prepared state"},
		{"a changed patch alone", true, &domain.SetupRecord{Line: "make setup", Files: append(slices.Clone(lockAtState), patched...)}, append(slices.Clone(lockAtState), repatched...), "app/patches/react-native+0.74.0.patch differs from the prepared state"},
		{"a changed setup line", true, &domain.SetupRecord{Line: "make setup-old", Files: lockAtState}, lockAtState, "the setup line differs from the one the prepared state ran"},
		{"a state with no record", true, nil, lockAtState, "the prepared state has no record of how it was set up"},
		{"a state whose Box had a variable the start's has not", true, &domain.SetupRecord{Line: "make setup", Files: lockAtState, Vars: map[string]string{"GH_TOKEN": "d1"}}, lockAtState, "the Box variables differ from the prepared state's (removed GH_TOKEN)"},
		{"a portal that does not say the state is current", false, same, lockAtState, "the prepared state is not the newest for this repository"},
	} {
		t.Run(c.name, func(t *testing.T) {
			setups, note := warmSetupStart(t, c.current, c.built, c.files)
			if len(setups) != 1 || setups[0].Skip != "" {
				t.Fatalf("setups %+v, want the line run", setups)
			}
			if want := "make setup\nsetup ran: " + c.why + "\ninstalled 41 packages"; note != want {
				t.Errorf("note %q, want %q", note, want)
			}
		})
	}
}
