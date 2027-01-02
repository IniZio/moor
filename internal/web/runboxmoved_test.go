package web

import (
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheBoxRowSaysItsPodMovedAndWhatItKept(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	for detail, want := range map[string]string{
		domain.MovedDetail(true, ""):                "Moved to another node; processes kept.",
		domain.MovedDetail(false, "restore failed"): "Moved to another node; processes restarted: restore failed.",
	} {
		if !boxPhases[domain.PhaseMoved] {
			t.Fatal("a moved note is not the Box's")
		}
		b := boxTimeline{at: now, notes: map[string]note{domain.PhaseMoved: {at: now, text: domain.NoteText(domain.PhaseMoved, detail), detail: detail}}}
		steps := boxSteps(domain.BoxReady, "Box ", b, domain.GroupDone, now)
		if len(steps) == 0 || !slices.Contains(steps[0].Log, want) {
			t.Errorf("the Box row: %+v, want %q", steps, want)
		}
	}
}
