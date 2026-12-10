package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// run is a finished candidate run on the input "pr-1" whose results table holds id:word pairs in order.
func run(task string, pairs ...string) domain.TryRow {
	r := domain.TryRow{TryTask: domain.TryTask{Task: domain.TaskID(task), Arm: domain.ArmCand, Case: "pr-1"}}
	for i := 0; i < len(pairs); i += 2 {
		r.Results = append(r.Results, domain.ResultRow{Result: pairs[i+1], Case: pairs[i]})
	}
	return r
}

func stillGoing(task string) domain.TryRow {
	r := run(task, "a", "passed")
	r.Minutes = -1
	return r
}

var agreementCases = []struct {
	name string
	rows []domain.TryRow
	want []domain.TryAgreement
}{
	{
		"an id with one word in every run agrees",
		[]domain.TryRow{run("1", "a", "passed", "b", "failed"), run("2", "a", "passed", "b", "failed")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 2, Cases: 2, SameCases: true}},
	},
	{
		"an id with differing words differs and shows each run's word",
		[]domain.TryRow{run("1", "a", "passed", "b", "failed"), run("2", "a", "passed", "b", "passed"), run("3", "a", "passed", "b", "failed")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2", "3"}, Agree: 1, Cases: 2, SameCases: true,
			Differ: []domain.CaseWords{{Case: "b", Words: []string{"failed", "passed", "failed"}}},
		}},
	},
	{
		"an id in only some runs is a selection difference, not counted in the agreement",
		[]domain.TryRow{run("1", "a", "passed", "b", "failed"), run("2", "a", "passed")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 1, Cases: 1, SameCases: false,
			Differ: []domain.CaseWords{{Case: "b", Words: []string{"failed", ""}}},
		}},
	},
	{
		"new and launch rows and rows without an id are left out",
		[]domain.TryRow{run("1", "a", "passed", "n", "new", "launch-1", "failed", "", "passed"), run("2", "a", "passed", "n", "new", "launch-2", "passed")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 1, Cases: 1, SameCases: true}},
	},
	{
		"a result of two words differs when its second word does, and shows both full results",
		[]domain.TryRow{run("1", "a", "edited passed"), run("2", "a", "edited failed")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 0, Cases: 1, SameCases: true,
			Differ: []domain.CaseWords{{Case: "a", Words: []string{"edited passed", "edited failed"}}},
		}},
	},
	{
		"a result of two words agrees when it is the same in every run",
		[]domain.TryRow{run("1", "a", "new passed"), run("2", "a", "new passed")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 1, Cases: 1, SameCases: true}},
	},
	{
		"push-cases and launch rows in every run are not cases",
		[]domain.TryRow{
			run("1", "a", "passed", "push-cases", "failed", "launch-web", "blocked"),
			run("2", "a", "passed", "push-cases", "passed", "launch-web", "blocked"),
		},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 1, Cases: 1, SameCases: true}},
	},
	{
		"a push-cases or launch row in only one run does not make the cases differ",
		[]domain.TryRow{run("1", "a", "passed", "push-cases", "passed", "launch-web", "blocked"), run("2", "a", "passed")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 1, Cases: 1, SameCases: true}},
	},
	{
		"a run still going is not one of the runs",
		[]domain.TryRow{run("1", "a", "passed"), stillGoing("5"), run("2", "a", "failed")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 0, Cases: 1, SameCases: true,
			Differ: []domain.CaseWords{{Case: "a", Words: []string{"passed", "failed"}}},
		}},
	},
	{
		"a run with no cases is named and left out of the agreement",
		[]domain.TryRow{run("1"), run("2", "a", "passed", "b", "failed"), run("3", "a", "passed", "b", "passed")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"2", "3"}, Silent: []domain.TaskID{"1"}, Agree: 1, Cases: 2, SameCases: true,
			Differ: []domain.CaseWords{{Case: "b", Words: []string{"failed", "passed"}}},
		}},
	},
	{
		"a run with only new and launch rows counts as having no cases",
		[]domain.TryRow{run("1", "a", "passed"), run("2", "a", "passed"), run("3", "n", "new", "launch-3", "failed")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Silent: []domain.TaskID{"3"}, Agree: 1, Cases: 1, SameCases: true}},
	},
	{
		"two runs with no cases leave one reporting run and no agreement to count",
		[]domain.TryRow{run("1", "a", "passed"), run("2"), run("3")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1"}, Silent: []domain.TaskID{"2", "3"}}},
	},
	{
		"every run with no cases still names them when a run drafted a case",
		[]domain.TryRow{run("1", "n", "new"), run("2")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Silent: []domain.TaskID{"1", "2"}}},
	},
	{
		"fewer than two finished runs give no report",
		[]domain.TryRow{run("1", "a", "passed"), stillGoing("5")},
		nil,
	},
	{
		"a group whose summaries hold no results table gives no report",
		[]domain.TryRow{run("1"), run("2")},
		nil,
	},
	{
		"each input and arm is its own group, in the order they first appear",
		[]domain.TryRow{
			run("1", "a", "passed"), withArm(run("2", "a", "passed"), "base", "pr-1"),
			run("3", "a", "passed"), withArm(run("4", "a", "failed"), "base", "pr-1"),
		},
		[]domain.TryAgreement{
			{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "3"}, Agree: 1, Cases: 1, SameCases: true},
			{
				Input: "pr-1", Arm: "base", Runs: []domain.TaskID{"2", "4"}, Agree: 0, Cases: 1, SameCases: true,
				Differ: []domain.CaseWords{{Case: "a", Words: []string{"passed", "failed"}}},
			},
		},
	},
}

func TestAGroupOfRunsAgreesPerCaseIdOnTheResultWord(t *testing.T) {
	for _, c := range agreementCases {
		if got := domain.TryAgreements(c.rows); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func withArm(r domain.TryRow, arm domain.TryArm, input string) domain.TryRow {
	r.Arm, r.Case = arm, input
	return r
}

func TestAnAgreementNamesTheRunsThatReportedNoCases(t *testing.T) {
	for _, c := range []struct {
		a    domain.TryAgreement
		want string
	}{
		{
			domain.TryAgreement{Runs: []domain.TaskID{"2", "3"}, Silent: []domain.TaskID{"1"}, Agree: 30, Cases: 30, SameCases: true},
			"30 of 30 cases agree in 2 runs · 1 run reported no cases · same cases selected: yes",
		},
		{domain.TryAgreement{Runs: []domain.TaskID{"1"}, Silent: []domain.TaskID{"2", "3"}}, "2 runs reported no cases"},
		{domain.TryAgreement{Silent: []domain.TaskID{"1", "2", "3"}}, "3 runs reported no cases"},
	} {
		if got := c.a.Totals(); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestAnAgreementStatesItsTotalsInOneLine(t *testing.T) {
	a := domain.TryAgreement{Runs: []domain.TaskID{"1", "2", "3"}, Agree: 28, Cases: 30, SameCases: true}
	if got, want := a.Totals(), "28 of 30 cases agree in 3 runs · same cases selected: yes"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	a = domain.TryAgreement{Runs: []domain.TaskID{"1", "2"}, Agree: 1, Cases: 1}
	if got, want := a.Totals(), "1 of 1 cases agree in 2 runs · same cases selected: no"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestARegressionAndAFailAgreeOnTheOutcomeButAlreadyFailingDoesNot(t *testing.T) {
	agree := domain.TryAgreements([]domain.TryRow{run("1", "a", "failed"), run("2", "a", "regression")})
	if len(agree) != 1 || agree[0].Agree != 1 || len(agree[0].Differ) != 0 {
		t.Errorf("fail and regression: %+v", agree)
	}
	differ := domain.TryAgreements([]domain.TryRow{run("1", "a", "failed"), run("2", "a", "already failing")})
	if len(differ) != 1 || differ[0].Agree != 0 || len(differ[0].Differ) != 1 {
		t.Errorf("fail and already failing: %+v", differ)
	}
}

func TestADraftedTestIsTheSameCaseWithOrWithoutItsNewSuffix(t *testing.T) {
	table := func(name string) []domain.ResultRow {
		return domain.ResultRows("| Area | Test | Steps | Result |\n|---|---|---|---|\n| Wish list | " + name + " | 1. Save | ❌ **Fail** |\n")
	}
	drafted := domain.TryRow{TryTask: domain.TryTask{Task: "1", Arm: domain.ArmCand, Case: "pr-1"}, Results: table("A visitor signs in first (new)")}
	stored := domain.TryRow{TryTask: domain.TryTask{Task: "2", Arm: domain.ArmCand, Case: "pr-1"}, Results: table("A visitor signs in first")}
	got := domain.TryAgreements([]domain.TryRow{drafted, stored})
	if len(got) != 1 || got[0].Agree != 1 || got[0].Cases != 1 || !got[0].SameCases {
		t.Errorf("agreement = %+v", got)
	}
}
