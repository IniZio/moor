package web

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func checkedOut() *script {
	return started(&script{id: "145"}).
		note(sec(10), domain.PhaseStarted, "").note(sec(20), domain.PhaseBox, "").note(sec(25), domain.PhaseDesk, "build-1").
		note(sec(40), domain.PhaseCheckout, "main at 5f0e2b1")
}

func setupStepOf(t *testing.T, s *script, state domain.State, now time.Duration) stepView {
	t.Helper()
	v := buildRun(taskIn("145", state), s.rows, start.Add(now))
	for _, st := range partOf(t, v, "setup").Steps {
		if st.Name == setupStepName {
			return st
		}
	}
	t.Fatalf("no setup step in %+v", partOf(t, v, "setup").Steps)
	return stepView{}
}

func TestASetupLineUnderWayIsTheRunningStepWithItsLineAndTheTailSoFar(t *testing.T) {
	s := checkedOut().note(sec(41), domain.PhaseSetupRunning, "make setup").
		note(sec(70), domain.PhaseSetupRunning, "make setup\ninstalling 12 of 41\ninstalling 13 of 41")
	st := setupStepOf(t, s, domain.Starting, sec(100))
	if st.Mark != domain.GroupRunning || st.Dur != "1m 00s" {
		t.Errorf("the step is %q for %q, want running for 1m 00s since the checkout ended", st.Mark, st.Dur)
	}
	if got := strings.Join(st.Log, "/"); got != "make setup/installing 12 of 41/installing 13 of 41" {
		t.Errorf("the step shows %q, want the line and the newest tail", got)
	}
	v := buildRun(taskIn("145", domain.Starting), s.rows, start.Add(sec(100)))
	var checkout stepView
	for _, x := range partOf(t, v, "setup").Steps {
		if strings.HasPrefix(x.Name, "Check out") {
			checkout = x
		}
	}
	if checkout.Mark != domain.GroupDone || checkout.Dur != "15s" || strings.Join(checkout.Log, "/") != "main/at 5f0e2b1" {
		t.Errorf("the checkout step is %+v, want done with its commit while the setup line runs", checkout)
	}
}

func TestAStartCarriedOnAfterARunnerRestartShowsAStepThatSaysSo(t *testing.T) {
	s := checkedOut().note(sec(30), domain.PhaseResumed, "the runner restarted while the task was starting")
	v := buildRun(taskIn("145", domain.Starting), s.rows, start.Add(sec(50)))
	for _, st := range partOf(t, v, "setup").Steps {
		if st.Name == resumedStepName {
			if st.Mark != domain.GroupDone || strings.Join(st.Log, "/") != "the runner restarted while the task was starting" {
				t.Fatalf("the step is %q showing %q", st.Mark, st.Log)
			}
			return
		}
	}
	t.Fatalf("no step says the start carried on: %+v", partOf(t, v, "setup").Steps)
}

func TestASetupLineThatJustBeganShowsTheLineBeforeAnyOutput(t *testing.T) {
	st := setupStepOf(t, checkedOut().note(sec(41), domain.PhaseSetupRunning, "make setup"), domain.Starting, sec(50))
	if st.Mark != domain.GroupRunning || strings.Join(st.Log, "/") != "make setup" {
		t.Errorf("the step is %q showing %q", st.Mark, st.Log)
	}
}

func TestAFinishedSetupLineShowsItsDurationAndTheTailItEndedWith(t *testing.T) {
	s := checkedOut().note(sec(41), domain.PhaseSetupRunning, "make setup\ninstalling 40 of 41").
		note(sec(200), domain.PhaseSetup, "make setup\ninstalled 41 packages\nready").
		note(sec(201), domain.PhasePrompt, "")
	st := setupStepOf(t, s, domain.Running, sec(210))
	if st.Mark != domain.GroupDone || st.Dur != "2m 40s" || strings.Join(st.Log, "/") != "make setup/installed 41 packages/ready" {
		t.Errorf("the step is %q for %q showing %q, want done in 2m 40s with the final tail", st.Mark, st.Dur, st.Log)
	}
}

func TestAFailedSetupLineLeavesItsStepFailedWithTheLastTailItShowed(t *testing.T) {
	s := checkedOut().note(sec(41), domain.PhaseSetupRunning, "make setup\nERROR: no space left")
	s.state(sec(90), domain.Starting, domain.Failed, "set up github.com/example-org/shop-web with make setup: ERROR: no space left")
	st := setupStepOf(t, s, domain.Failed, sec(100))
	if st.Mark != domain.GroupFailed || strings.Join(st.Log, "/") != "make setup/ERROR: no space left" {
		t.Errorf("the step is %q showing %q, want failed with the last tail", st.Mark, st.Log)
	}
}

func TestTheSnapshotCarriesTheSetupStepAsTheRunPageDrawsIt(t *testing.T) {
	s := checkedOut().note(sec(41), domain.PhaseSetupRunning, "make setup\ninstalling 13 of 41")
	v := buildRun(taskIn("145", domain.Starting), s.rows, start.Add(sec(100)))
	got := setupJSONOf(v)
	if got == nil || got.State != "running" || got.Duration != "1m 00s" || got.Line != "make setup" || strings.Join(got.Output, "/") != "installing 13 of 41" {
		t.Errorf("setup = %+v, want the running step with its line and the tail", got)
	}
	if none := setupJSONOf(buildRun(taskIn("145", domain.Running), (&script{id: "145"}).setUp().rows, start.Add(min2(1, 0)))); none != nil {
		t.Errorf("a task with no setup line has setup %+v", none)
	}
}
