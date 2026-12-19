package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAFailedBuildWithNoReasonEndsItsWordsWithoutAColon(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		failure                         string
		line, box, headline, newerFails string
	}{
		{
			"make: *** [setup] Error 2\nmore", "Failed: make: *** [setup] Error 2", "Failed on build-1: make: *** [setup] Error 2",
			"Failed 3h ago: make: *** [setup] Error 2", "A newer build failed 3h ago: make: *** [setup] Error 2",
		},
		{"", "Failed", "Failed on build-1", "Failed 3h ago", "A newer build failed 3h ago"},
		{" \n\t", "Failed", "Failed on build-1", "Failed 3h ago", "A newer build failed 3h ago"},
	} {
		failed := domain.WarmRow{Key: "k2", Phase: domain.WarmFailed, Failure: c.failure, QueuedAt: now.Add(-4 * time.Hour), EndedAt: now.Add(-3 * time.Hour)}
		m := domain.RepositoryMachine{Name: "build-1", Rows: []domain.WarmRow{failed}}
		line := machineLine(m)
		box := boxOf([]repoMachineView{{Kind: "failed", Name: "build-1", Line: line}})
		headline, _, _ := warmWords(m, now)
		ready := domain.WarmRow{Key: "k1", Phase: domain.WarmReady, QueuedAt: now.Add(-9 * time.Hour), BuiltAt: now.Add(-8 * time.Hour), EndedAt: now.Add(-8 * time.Hour)}
		_, detail, _ := warmWords(domain.RepositoryMachine{Name: "build-1", Rows: []domain.WarmRow{ready, failed}}, now)
		for _, got := range [][2]string{{line, c.line}, {box.Line, c.box}, {headline, c.headline}, {detail, c.newerFails}} {
			if got[0] != got[1] {
				t.Errorf("failure %q: got %q, want %q", c.failure, got[0], got[1])
			}
		}
	}
}
