package web

import (
	"context"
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

func TestTheWarmStateLineLeadsTheContainersStepUnderSetUp(t *testing.T) {
	line := "Warm state 3f9a2c from main at 8d1e04f, built 2 days ago"
	s := started(&script{id: "145"}).note(sec(7), domain.PhaseWarm, line).
		note(sec(8), domain.PhaseStarted, "").note(sec(15), domain.PhaseBox, "").note(sec(17), domain.PhaseDesk, "build-1")
	if got := stepLines(t, s); len(got) < 2 || got[1] != "Start the containers 2s "+line+"/images already on the machine" {
		t.Fatalf("steps = %q", got)
	}
	older := started(&script{id: "145"}).note(sec(7), domain.PhaseWarm, "Cold: "+domain.ColdNone).note(sec(9), domain.PhaseBox, "")
	if got := stepLines(t, older); len(got) < 2 || !strings.HasPrefix(got[1], "Start desk and Box 3s Cold: "+domain.ColdNone+"/box up") {
		t.Fatalf("steps of a runner that tells its notes at the end = %q", got)
	}
}

func TestAWarmFailureTheLineCutFollowsInFullOnItsOwnLine(t *testing.T) {
	line, reason := "Cold: "+domain.ColdFailed+". A newer build, abcdef, failed: check out: fatal…", "check out: fatal: clone of 'git@example.org:org/lib.git' failed"
	s := started(&script{id: "145"}).note(sec(7), domain.PhaseWarm, line+"\n"+reason).
		note(sec(8), domain.PhaseStarted, "").note(sec(15), domain.PhaseBox, "").note(sec(17), domain.PhaseDesk, "build-1")
	if got := stepLines(t, s); len(got) < 2 || got[1] != "Start the containers 2s "+line+"/"+reason+"/images already on the machine" {
		t.Fatalf("steps = %q", got)
	}
}

func TestAPullUnderWayShowsAsTheRunningStepWithTheTimeItBegan(t *testing.T) {
	s := started(&script{id: "145"}).note(sec(8), domain.PhasePulling, "moor-fresh-box:rv")
	got := stepLines(t, s)
	if len(got) < 3 || got[1] != "Pull moor-fresh-box:rv 1m 54s pulling since 11:42:11" || got[2] != "Start the containers  " {
		t.Fatalf("steps = %q, want the pull as the step in progress and the containers after it, not yet started", got)
	}
	if st := partOf(t, buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(2, 0))), "setup").Steps[1]; st.Mark != domain.GroupRunning {
		t.Errorf("the pull step is marked %q, want running", st.Mark)
	}
}

func TestAPullThatEndedJoinsTheNoteThatBeganItIntoOneStep(t *testing.T) {
	s := started(&script{id: "145"}).
		note(sec(8), domain.PhasePulling, "moor-fresh-box:rv").note(sec(50), domain.PhasePulled, "moor-fresh-box:rv in 41.9s").
		note(sec(51), domain.PhasePulling, "moor-fresh-desk:rv").note(sec(55), domain.PhasePulled, "moor-fresh-desk:rv in 3.8s").
		note(sec(56), domain.PhaseStarted, "")
	got := stepLines(t, s)
	if len(got) < 4 || got[1] != "Pull moor-fresh-box:rv 44s took 41.9s" || got[2] != "Pull moor-fresh-desk:rv 5s took 3.8s" || strings.Contains(strings.Join(got, "\n"), "pulling since") {
		t.Fatalf("steps = %q, want one finished step for each image", got)
	}
}

func TestAStartThatPulledNothingSaysTheImagesWereAlreadyOnTheMachine(t *testing.T) {
	s := started(&script{id: "145"}).
		note(sec(8), domain.PhaseStarted, "").note(sec(15), domain.PhaseBox, "").note(sec(17), domain.PhaseDesk, "build-1")
	got := stepLines(t, s)
	if len(got) < 2 || got[1] != "Start the containers 2s images already on the machine" {
		t.Fatalf("steps = %q, want the containers step to say the images were already on the machine", got)
	}
	var html strings.Builder
	step := partOf(t, buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(2, 0))), "setup").Steps[1]
	if err := stepRow("setup", 1, step).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if got := html.String(); !strings.Contains(got, "images already on the machine") || strings.Contains(got, "Nothing to show yet.") {
		t.Errorf("the step renders %q, want the images already on the machine and not the empty-log text", got)
	}
}

func TestAStartThatPulledKeepsItsPullLinesAndNeverSaysTheImagesWereOnTheMachine(t *testing.T) {
	s := started(&script{id: "145"}).
		note(sec(8), domain.PhasePulling, "moor-fresh-box:rv").note(sec(50), domain.PhasePulled, "moor-fresh-box:rv in 41.9s").
		note(sec(56), domain.PhaseStarted, "")
	got := strings.Join(stepLines(t, s), "\n")
	if !strings.Contains(got, "Pull moor-fresh-box:rv 44s took 41.9s") || strings.Contains(got, "already on the machine") {
		t.Errorf("steps = %q", got)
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
