package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A reopened task's Activity shows the steps of its newest run, with that run's times, and its worked time leaves out
// the time it sat ended between the runs.
func TestAReopenedTaskShowsTheStepsOfItsNewestRunAndWorkedTimeWithoutTheGap(t *testing.T) {
	rows := (&script{id: "9"}).
		state(0, 0, domain.Queued, "started").state(sec(6), domain.Queued, domain.Starting, "slot taken on build-1").
		note(sec(8), domain.PhaseStarted, "").note(sec(11), domain.PhaseDesk, "build-1").
		note(sec(28), domain.PhaseCheckout, "main at 5f0e2b1").note(sec(31), domain.PhasePrompt, "").
		state(sec(31), domain.Starting, domain.Running, "desk and proxy up").
		note(sec(40), domain.PhaseSkillsPlaced, "none").
		state(min2(1, 0), domain.Running, domain.Done, "ended by person").
		state(min2(5, 0), domain.Done, domain.Queued, "reopened by Mia").note(min2(5, 0), domain.PhaseReopened, "Mia").
		state(min2(5, 6), domain.Queued, domain.Starting, "slot taken on build-1").
		note(min2(5, 8), domain.PhaseStarted, "").note(min2(5, 11), domain.PhaseDesk, "build-1").
		note(min2(5, 28), domain.PhaseCheckout, "5f0e2b1 at 5f0e2b1").note(min2(5, 31), domain.PhasePrompt, "").
		state(min2(5, 31), domain.Starting, domain.Running, "desk and proxy up").
		state(min2(6, 5), domain.Running, domain.Done, "ended by person").rows
	task := taskIn("9", domain.Done)
	task.EndedAt = start.Add(min2(6, 5))
	v := buildRun(task, rows, start.Add(min2(7, 0)))
	var got []string
	for _, s := range partOf(t, v, "setup").Steps {
		got = append(got, s.At+" "+s.Name+" "+s.Dur)
	}
	want := []string{
		"11:47 Wait for a machine 6s", "11:47 Start the containers 2s", "11:47 Desk ready 3s",
		"11:47 Check out example-org/shop-web 17s", "11:47 Send the prompt 3s",
	}
	if len(got) != len(want) {
		t.Fatalf("steps = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("step %d = %q, want %q", i, got[i], want[i])
		}
	}
	if agent := partOf(t, v, "agent"); agent.At != "11:47" || agent.Dur != "34s" {
		t.Errorf("agent part at %q for %q, want the second run's: 11:47 for 34s", agent.At, agent.Dur)
	}
	if v.Facts.Dur != "2m 05s" {
		t.Errorf("worked %q, want 2m 05s: 1m 00s, then 1m 05s, and not the 4m between", v.Facts.Dur)
	}
}

// A task whose containers are gone takes a short placeholder, and the line above the box says what a message does.
func TestAnEndedTaskWhoseContainersAreGoneSaysWhatAMessageDoesAboveTheBox(t *testing.T) {
	task := taskIn("9", domain.Done)
	task.EndedAt = start
	task.KeepUntil = start.Add(min2(1, 0))
	task.Harness = "standin"
	v := runView{Facts: factsView{Harness: "standin"}, ContainersGone: true}
	if got := messageOf(task, v).Placeholder; got != "Message standin to start it again" {
		t.Errorf("placeholder %q", got)
	}
	want := "Its Box was removed 28 Nov 11:43. A message starts it again, and standin reads the conversation so far first. Files it never pushed are gone."
	if got := boxKeptLine(task, false, start.Add(min2(5, 0))); got != want {
		t.Errorf("box line %q, want %q", got, want)
	}
}

// A reopened task waiting for a machine waits in its first step, not past it on the first run's pick.
func TestAReopenedTaskWaitingForAMachineIsAtItsFirstStep(t *testing.T) {
	rows := (&script{id: "9"}).setUp().
		state(min2(1, 0), domain.Running, domain.Done, "ended by person").
		state(min2(5, 0), domain.Done, domain.Queued, "reopened by Mia").note(min2(5, 0), domain.PhaseReopened, "Mia").rows
	v := buildRun(taskIn("9", domain.Queued), rows, start.Add(min2(5, 9)))
	steps := partOf(t, v, "setup").Steps
	if steps[0].Name != "Wait for a machine" || steps[0].Mark != domain.GroupRunning || steps[0].Dur != "9s" || steps[0].At != "11:47" {
		t.Errorf("first step %+v, want waiting for a machine since 11:47 for 9s", steps[0])
	}
}
