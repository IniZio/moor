package web

import (
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheBoxRowSaysACommandRanOutOfMemory(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	detail := "Box web command 4 stopped for memory; commands in this Box may use 768 MiB"
	if !boxPhases[domain.PhaseOutOfMemory] {
		t.Fatal("an out of memory note is not the Box's")
	}
	b := boxTimeline{at: now, notes: map[string]note{domain.PhaseOutOfMemory: {at: now, text: domain.NoteText(domain.PhaseOutOfMemory, detail), detail: detail}}}
	steps := boxSteps(domain.BoxReady, "Box ", b, domain.GroupDone, now)
	if want := "Out of memory: " + detail + "."; len(steps) == 0 || !slices.Contains(steps[0].Log, want) {
		t.Errorf("the Box row: %+v, want %q", steps, want)
	}
}
