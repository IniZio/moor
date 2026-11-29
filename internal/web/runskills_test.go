package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheSkillsTheDeskGotAreAStepAfterThePromptWasSent(t *testing.T) {
	s := started(&script{id: "145"}).
		note(sec(10), domain.PhaseDesk, "build-1").note(sec(20), domain.PhaseBox, "").
		note(sec(24), domain.PhaseCheckout, "main at 5f0e2b1").note(sec(40), domain.PhaseSetup, "make setup").
		note(sec(45), domain.PhasePrompt, "").state(sec(45), domain.Starting, domain.Running, "up").
		note(sec(49), domain.PhaseSkillsPlaced, "dependency-audit, repository-notes at 9d8c7b6\nThe pinned skill example-org/skills/lint@3f2a1b0 is not placed: not allowed.")
	got := strings.Join(stepLines(t, s), "\n")
	want := "Send the prompt 5s typed by Mia//Add a coupon field/to checkout\nPlace the skills 4s dependency-audit, repository-notes at 9d8c7b6/The pinned skill example-org/skills/lint@3f2a1b0 is not placed: not allowed."
	if !strings.Contains(got, want) {
		t.Errorf("steps = %q, want the skills step after the prompt: %q", got, want)
	}
}

func TestATaskWithNoSkillsNoteHasNoSkillsStep(t *testing.T) {
	if got := strings.Join(stepLines(t, (&script{id: "145"}).setUp()), "\n"); strings.Contains(got, "skills") {
		t.Errorf("steps = %q", got)
	}
}
