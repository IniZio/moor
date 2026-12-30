package machine

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (k *keepRig) allUp(id domain.TaskID) {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	k.link.parts[string(id)] = []wire.ListedPart{
		{Name: "box", State: "running"},
		{Name: "boxproxy", State: "running"},
		{Name: "desk", State: "running"},
		{Name: "deskproxy", State: "running"},
		{Name: "relay", State: "running"},
	}
}

func (k *keepRig) exits(id domain.TaskID, part string, code int) {
	k.link.mu.Lock()
	defer k.link.mu.Unlock()
	for i, p := range k.link.parts[string(id)] {
		if p.Name == part {
			p.State, p.ExitCode, p.FinishedAt = "exited", code, k.clock.Now()
			k.link.parts[string(id)][i] = p
		}
	}
}

// docker stop on each container in turn, the runner up, revives each: a first exit is no exit again. The agent is told once.
func TestContainersStoppedOneAfterAnotherAreEachRevivedAndTheAgentIsToldOnce(t *testing.T) {
	for _, order := range [][]string{{"desk", "deskproxy", "relay", "boxproxy"}, {"deskproxy", "desk", "boxproxy", "relay"}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			k := stoppedInTurn(t, order)
			ids := map[string]bool{}
			for _, l := range k.linesTo("t1", domain.RevivedOpening) {
				ids[l.ID] = true
			}
			if n, notes := len(k.revives("t1")), k.revivedNotes("t1", domain.PhaseRevived); n != len(order) || len(notes) != 1 || len(ids) != 1 {
				t.Errorf("%d revives, notes %q and lines under ids %v; want a revive per stop, one note and one line the runner types once", n, notes, ids)
			}
		})
	}
}

func stoppedInTurn(t *testing.T, order []string) *keepRig {
	t.Helper()
	k := reviveRig(t, wire.Proto)
	k.taskOn("t1")
	k.allUp("t1")
	for _, p := range order {
		k.clock.Advance(5 * time.Second)
		k.exits("t1", p, 137)
		k.reconcile()
		if got := k.load("t1"); got.State != domain.Running {
			t.Fatalf("after the %s stopped the task is %s: %s", p, got.State, got.Failure)
		}
	}
	return k
}

// Only a part moor started that exits within ten minutes of that start fails the task, whatever moor started after it.
func TestAPartThatExitsWithinTenMinutesOfTheStartMoorGaveItFailsTheTask(t *testing.T) {
	k := reviveRig(t, wire.Proto)
	k.taskOn("t1")
	k.allUp("t1")
	k.exits("t1", "desk", 137)
	k.reconcile()
	k.clock.Advance(2 * time.Minute)
	k.exits("t1", "relay", 0)
	k.reconcile()
	if got := k.load("t1"); got.State != domain.Running {
		t.Fatalf("after the relay's first exit the task is %s: %s", got.State, got.Failure)
	}
	k.clock.Advance(time.Minute)
	k.exits("t1", "desk", 137)
	k.reconcile()
	want := "the desk container exited with code 137 again, 3 minutes after moor started it again"
	if got := k.load("t1"); got.State != domain.Failed || got.Failure != want {
		t.Errorf("the task is %s with %q, want failed with %q", got.State, got.Failure, want)
	}
}
