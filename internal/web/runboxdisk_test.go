package web

import (
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheBoxRowSaysWhatItsDiskDid(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	if !boxPhases[domain.PhaseDisk] {
		t.Fatal("a disk note is not the Box's")
	}
	for detail, want := range map[string]string{
		domain.DiskGrew(40 << 30):                                  "Disk grew to 40 GiB.",
		domain.DiskFull(60<<30, 5<<30):                             "Disk reached its 60 GiB limit with under 5 GiB free.",
		domain.DiskRefused(40<<30, "exceeded quota: disk\n used."): "Disk could not grow to 40 GiB: exceeded quota: disk used.",
	} {
		_, read := domain.NotePhase(domain.NoteText(domain.PhaseDisk, detail))
		b := boxTimeline{at: now, notes: map[string]note{domain.PhaseDisk: {at: now, detail: read}}}
		if steps := boxSteps(domain.BoxReady, "Box ", b, domain.GroupDone, now); !slices.Contains(steps[0].Log, want) {
			t.Errorf("the Box row: %+v, want %q", steps, want)
		}
	}
}
