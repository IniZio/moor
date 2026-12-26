package web

import (
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheBoxRowSaysWhetherItsMemoryGuardIsOn(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	detail := "off on this machine, as it runs cgroup v1, which cannot split a Box's memory. A command that runs out of memory may stop the whole Box"
	b := boxTimeline{starting: now.Add(-time.Minute), at: now, notes: map[string]note{domain.PhaseMemory: {at: now, text: domain.PhaseMemory, detail: detail}}}
	steps := boxSteps(domain.BoxReady, "Box ", b, domain.GroupDone, now)
	if len(steps) == 0 || !slices.Contains(steps[0].Log, "Memory guard "+detail+".") {
		t.Errorf("the Box row: %+v, want its log to say the guard is off and why", steps)
	}
}
