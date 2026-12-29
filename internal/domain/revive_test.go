package domain

import (
	"testing"
	"time"
)

var reviveNow = time.Date(2026, 12, 29, 4, 12, 0, 0, time.UTC)

// fiveParts lists a task's five containers, each running unless named in down with its state and exit code.
func fiveParts(down map[string]ListedPart) []ListedPart {
	var out []ListedPart
	for _, n := range []string{"box", "boxproxy", "desk", "deskproxy", "relay"} {
		p, ok := down[n]
		if !ok {
			p = ListedPart{Name: n, State: PartUp}
		}
		p.Name = n
		out = append(out, p)
	}
	return out
}

func TestReviveStartsATaskWhosePartsAllExitedAndIgnoresItsBox(t *testing.T) {
	parts := fiveParts(map[string]ListedPart{"box": {State: PartMissing}, "desk": {State: PartExited, Code: 137}, "relay": {State: PartExited}})
	for _, s := range []State{Running, Waiting} {
		if got := Revive(Task{State: s}, parts, time.Time{}, reviveNow, true); got != (Revival{Step: ReviveStart}) {
			t.Errorf("a %s task: %+v, want a revive", s, got)
		}
	}
	if got := Revive(Task{State: Running}, fiveParts(nil), time.Time{}, reviveNow, true); got != (Revival{}) {
		t.Errorf("every part runs: %+v, want nothing", got)
	}
}

func TestReviveFailsWithTodaysReasonForAPartGoneOrARunnerThatCannotRevive(t *testing.T) {
	gone := fiveParts(map[string]ListedPart{"desk": {State: PartMissing}, "relay": {State: PartExited, Code: 1}})
	want := Revival{Step: ReviveFail, Reason: "the desk container is gone, the relay container exited with code 1"}
	if got := Revive(Task{State: Running}, gone, time.Time{}, reviveNow, true); got != want {
		t.Errorf("a part gone: %+v, want %+v", got, want)
	}
	exited := fiveParts(map[string]ListedPart{"desk": {State: PartExited, Code: 137}})
	if got := Revive(Task{State: Running}, exited, time.Time{}, reviveNow, false); got != (Revival{Step: ReviveFail, Reason: "the desk container exited with code 137"}) {
		t.Errorf("an old runner: %+v, want today's failure", got)
	}
	dead := fiveParts(map[string]ListedPart{"desk": {State: PartDead, Code: 2}})
	if got := Revive(Task{State: Running}, dead, time.Time{}, reviveNow, true); got.Step != ReviveFail {
		t.Errorf("a dead desk: %+v, want a failure", got)
	}
}

func TestAPartThatExitsAgainWithinTenMinutesOfARevivalFailsTheTask(t *testing.T) {
	exited := fiveParts(map[string]ListedPart{"desk": {State: PartExited, Code: 137}})
	got := Revive(Task{State: Running}, exited, reviveNow.Add(-3*time.Minute), reviveNow, true)
	want := Revival{Step: ReviveFail, Reason: "the desk container exited with code 137 again, 3 minutes after moor started it again"}
	if got != want {
		t.Errorf("3 minutes on: %+v, want %+v", got, want)
	}
	two := fiveParts(map[string]ListedPart{"desk": {State: PartExited, Code: 137}, "relay": {State: PartExited}})
	if got := Revive(Task{State: Running}, two, reviveNow.Add(-30*time.Second), reviveNow, true).Reason; got != "the desk container exited with code 137 again, the relay container exited with code 0 again, under a minute after moor started them again" {
		t.Errorf("two parts at once: %q", got)
	}
	if got := Revive(Task{State: Running}, exited, reviveNow.Add(-11*time.Minute), reviveNow, true); got != (Revival{Step: ReviveStart}) {
		t.Errorf("11 minutes on: %+v, want a second revive", got)
	}
}

func TestReviveLeavesATaskStillStartingOrPastItsDeadline(t *testing.T) {
	exited := fiveParts(map[string]ListedPart{"desk": {State: PartExited, Code: 137}})
	if got := Revive(Task{State: Starting}, exited, time.Time{}, reviveNow, true); got != (Revival{}) {
		t.Errorf("a starting task: %+v, want nothing: its start resumes it", got)
	}
	late := Task{State: Running, Deadline: reviveNow.Add(-time.Hour)}
	if got := Revive(late, exited, time.Time{}, reviveNow, true); got != (Revival{}) {
		t.Errorf("past its deadline: %+v, want nothing: the time limit ends it", got)
	}
}

func TestTheRevivedNoteSaysWhatTheAgentGotAndTheLineIsOwedUntilItGoesIn(t *testing.T) {
	if got := RevivedWords(false, false); got != "its machine restarted; the agent's session was resumed" {
		t.Errorf("resumed, resting: %q", got)
	}
	if got := RevivedWords(true, false); got != "its machine restarted; the agent started again from a written summary of this conversation" {
		t.Errorf("on the summary, resting: %q", got)
	}
	note := EventRow{Seq: 7, Kind: KindNote, At: reviveNow, Data: []byte(`{"text":"` + NoteText(PhaseRevived, RevivedWords(false, true)) + `"}`)}
	id, line, owed := RevivedOwed(2, []EventRow{note})
	want := "moor: the machine restarted at 04:12 UTC and your session was resumed, which cut your turn. Every Box stopped with its files kept and its processes gone: box_start before a command, check what your last command left, then carry on."
	if id != "revived-2-7" || line != want || !owed {
		t.Fatalf("owed = %q %q %v, want revived-2-7 %q", id, line, owed, want)
	}
	if !(MessageData{Role: RolePerson, Source: SourceTranscript, Text: line}).ByMoor() {
		t.Error("the revived line reads as a person's")
	}
	out := EventRow{Seq: 8, Kind: KindNote, Data: []byte(`{"text":"` + NoteText(PhaseLineOut, id) + `"}`)}
	if _, _, owed := RevivedOwed(2, []EventRow{note, out}); owed {
		t.Error("the line is owed after its line out note")
	}
	resting := EventRow{Seq: 7, Kind: KindNote, At: reviveNow, Data: []byte(`{"text":"` + NoteText(PhaseRevived, RevivedWords(false, false)) + `"}`)}
	if _, _, owed := RevivedOwed(2, []EventRow{resting}); owed {
		t.Error("a line is owed to an agent that rested")
	}
}
