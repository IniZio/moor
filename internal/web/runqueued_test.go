package web

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAQueuedTaskSaysItWaitsForProcessors(t *testing.T) {
	why := "r1 has under 2 processors free"
	rows := (&script{id: "151"}).state(0, 0, domain.Queued, "started").note(sec(3), domain.PhaseLowCPU, why).rows
	steps := partOf(t, buildRun(taskIn("151", domain.Queued), rows, start.Add(time.Minute)), partSetup).Steps
	if got := strings.Join(steps[0].Log, "|"); got != "queued at 11:42:03|"+domain.NoteText(domain.PhaseLowCPU, why) {
		t.Fatalf("the wait step says %q, want the processor wait", got)
	}
}

func TestAQueuedTaskSaysWhyAMachineLeftItInItsWaitStep(t *testing.T) {
	why := "r1's runner speaks protocol 7; this task keeps a work tree per repository, which needs 8"
	rows := (&script{id: "151"}).state(0, 0, domain.Queued, "started").note(sec(3), domain.PhaseQueuedForRunner, why).rows
	steps := partOf(t, buildRun(taskIn("151", domain.Queued), rows, start.Add(time.Minute)), partSetup).Steps
	if got := strings.Join(steps[0].Log, "|"); got != "queued at 11:42:03|"+domain.NoteText(domain.PhaseQueuedForRunner, why) {
		t.Fatalf("the wait step says %q, want the reason a machine left the task", got)
	}
}
