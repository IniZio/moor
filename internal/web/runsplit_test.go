package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func stepLines(t *testing.T, s *script) []string {
	t.Helper()
	v := buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(2, 0)))
	var out []string
	for _, st := range partOf(t, v, "setup").Steps {
		out = append(out, st.Name+" "+st.Dur+" "+strings.Join(st.Log, "/"))
	}
	return out
}

func started(s *script) *script {
	return s.state(0, 0, domain.Waiting, "started").state(sec(6), domain.Waiting, domain.Starting, "slot taken on build-1")
}

func TestStartingTheDeskAndBoxShowsEachPullTheContainersAndWhenEachIsReady(t *testing.T) {
	s := started(&script{id: "145"}).
		note(sec(10), domain.PhasePulled, "moor-fresh-box:rv in 3.1s").note(sec(52), domain.PhasePulled, "moor-fresh-desk:rv in 41.2s").
		note(sec(56), domain.PhaseStarted, "").note(sec(70), domain.PhaseBox, "").note(sec(80), domain.PhaseDesk, "build-1").
		note(sec(83), domain.PhaseCheckout, "main at 5f0e2b1").note(sec(84), domain.PhasePrompt, "").state(sec(84), domain.Starting, domain.Running, "up")
	want := []string{
		"Wait for a machine 6s queued at 11:42:03/picked by build-1 at 11:42:09",
		"Pull moor-fresh-box:rv 4s took 3.1s",
		"Pull moor-fresh-desk:rv 42s took 41.2s",
		"Start the containers 4s ",
		"Box ready 14s box up",
		"Desk ready 10s desk up: build-1",
		"Check out example-org/shop-web 3s main/at 5f0e2b1",
	}
	got := stepLines(t, s)
	if len(got) != len(want)+1 {
		t.Fatalf("steps = %q", got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("step %d = %q, want %q", i, got[i], w)
		}
	}
}

func TestAnImageThatWasNotPulledHasNoPullStep(t *testing.T) {
	s := started(&script{id: "145"}).
		note(sec(8), domain.PhaseStarted, "").note(sec(15), domain.PhaseBox, "").note(sec(17), domain.PhaseDesk, "build-1").
		note(sec(20), domain.PhaseCheckout, "main at 5f0e2b1").note(sec(21), domain.PhasePrompt, "").state(sec(21), domain.Starting, domain.Running, "up")
	if got := strings.Join(stepLines(t, s), "\n"); strings.Contains(got, "Pull") || !strings.Contains(got, "Start the containers 2s") {
		t.Errorf("steps = %q", got)
	}
}
