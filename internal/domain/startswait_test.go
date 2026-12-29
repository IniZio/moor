package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheLineOfStartedTasksNamesEachWithItsEndAndResult(t *testing.T) {
	started := []domain.Task{
		{ID: "12", State: domain.Done, Spec: &domain.Spec{Name: "Project map"}},
		{ID: "13", State: domain.Failed, Spec: &domain.Spec{Name: "Docs"}, Failure: "time limit reached\nmore"},
	}
	results := map[domain.TaskID]domain.ResultVersion{"12": {Line: "map of 4 features\nsecond", EntryURL: "https://moor.example/results/12/1"}}
	line, ended := domain.StartsEndedLine(started, results)
	want := domain.StartsEndedPrefix + " Project map #12 done, result: map of 4 features https://moor.example/results/12/1; Docs #13 failed (time limit reached), no result published."
	if !ended || line != want {
		t.Errorf("line %q ended %v,\nwant %q", line, ended, want)
	}
}

func TestStartedTasksHaveNotEndedWhileAnyLives(t *testing.T) {
	started := []domain.Task{{ID: "12", State: domain.Done}, {ID: "13", State: domain.Queued}}
	if line, ended := domain.StartsEndedLine(started, nil); ended || line != "" {
		t.Errorf("line %q ended %v, want no line while #13 is queued", line, ended)
	}
}

func TestATaskThatStartedNoneHasNothingToWaitFor(t *testing.T) {
	if line, ended := domain.StartsEndedLine(nil, nil); !ended || line != domain.StartsEndedPrefix+" none, as this task started no task." {
		t.Errorf("line %q ended %v", line, ended)
	}
}

func TestAWaitForStartedTasksIsNoWaitForAPerson(t *testing.T) {
	started := domain.Task{State: domain.Waiting, Awaits: domain.AwaitsStarted}
	asked := domain.Task{State: domain.Waiting}
	if !started.WaitsForStarted() || started.WaitsForPerson() || !started.BoxesSleep() {
		t.Errorf("a task waiting for its started tasks reads as %v %v %v", started.WaitsForStarted(), started.WaitsForPerson(), started.BoxesSleep())
	}
	if asked.WaitsForStarted() || !asked.WaitsForPerson() || asked.BoxesSleep() {
		t.Errorf("a task waiting for a person reads as %v %v %v", asked.WaitsForStarted(), asked.WaitsForPerson(), asked.BoxesSleep())
	}
	for _, c := range []struct {
		awaits        domain.Awaits
		person, wants bool
	}{{domain.AwaitsParked, true, false}, {domain.AwaitsSlotAsked, true, true}, {domain.AwaitsSlot, false, true}} {
		parked := domain.Task{State: domain.Waiting, Awaits: c.awaits}
		if parked.WaitsForPerson() != c.person || parked.WantsSlot() != c.wants || !parked.BoxesSleep() || !parked.HoldsNoSlot() || parked.WaitsForStarted() {
			t.Errorf("%s reads as %+v", c.awaits, parked)
		}
	}
}

func TestAWaitForStartedTasksMovesBackToRunningOrFailsAtItsTime(t *testing.T) {
	for _, c := range []struct {
		from domain.State
		on   domain.Signal
		want domain.State
	}{
		{domain.Running, domain.WaitStarted, domain.Waiting},
		{domain.Waiting, domain.StartsEnded, domain.Running},
		{domain.Waiting, domain.TimeLimit, domain.Failed},
	} {
		for _, f := range []domain.Flow{domain.Plain, domain.Evented, domain.Answering} {
			if got, err := domain.Next(f, c.from, c.on); err != nil || got != c.want {
				t.Errorf("%s on %s in %s = %s, %v; want %s", c.from, c.on, f, got, err, c.want)
			}
		}
	}
}

func TestTheNewestStandingResultSkipsWithdrawnVersions(t *testing.T) {
	vs := []domain.ResultVersion{{N: 1}, {N: 2}, {N: 3, WithdrawnBy: 4}}
	if got, ok := domain.StandingVersion(vs); !ok || got.N != 2 {
		t.Errorf("newest standing = %d, %v; want 2", got.N, ok)
	}
	if _, ok := domain.StandingVersion(nil); ok {
		t.Error("no versions gave a result")
	}
}
