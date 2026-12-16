package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// outcomeOf is the outcome of each word the runs below write, as their tasks' specs could list them.
var outcomeOf = map[string]domain.Outcome{
	"Pass": domain.OutcomePass, "Same": domain.OutcomePass, "Fail": domain.OutcomeFail, "Regression": domain.OutcomeFail,
	"Blocked": domain.OutcomeBlocked, "Skipped": domain.OutcomeSkip, "Dropped": domain.OutcomeSkip,
}

// run is a finished candidate run on the input "pr-1" whose results table holds id:word pairs in order.
func run(task string, pairs ...string) domain.TryRow {
	r := domain.TryRow{TryTask: domain.TryTask{Task: domain.TaskID(task), Arm: domain.ArmCand, Case: "pr-1"}}
	for i := 0; i < len(pairs); i += 2 {
		r.Results = append(r.Results, domain.CaseRow{Result: pairs[i+1], Outcome: outcomeOf[pairs[i+1]], Case: pairs[i]})
	}
	return r
}

func stillGoing(task string) domain.TryRow {
	r := run(task, "a", "Pass")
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
		[]domain.TryRow{run("1", "a", "Pass", "b", "Fail"), run("2", "a", "Pass", "b", "Fail")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 2, Cases: 2, SameCases: true}},
	},
	{
		"an id with differing words differs and shows each run's word",
		[]domain.TryRow{run("1", "a", "Pass", "b", "Fail"), run("2", "a", "Pass", "b", "Pass"), run("3", "a", "Pass", "b", "Fail")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2", "3"}, Agree: 1, Cases: 2, SameCases: true,
			Differ: []domain.CaseWords{{Case: "b", Words: []string{"Fail", "Pass", "Fail"}}},
		}},
	},
	{
		"an id in only some runs is a selection difference, not counted in the agreement",
		[]domain.TryRow{run("1", "a", "Pass", "b", "Fail"), run("2", "a", "Pass")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 1, Cases: 1, SameCases: false,
			Differ: []domain.CaseWords{{Case: "b", Words: []string{"Fail", ""}}},
		}},
	},
	{
		"a run still going is not one of the runs",
		[]domain.TryRow{run("1", "a", "Pass"), stillGoing("5"), run("2", "a", "Fail")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "2"}, Agree: 0, Cases: 1, SameCases: true,
			Differ: []domain.CaseWords{{Case: "a", Words: []string{"Pass", "Fail"}}},
		}},
	},
	{
		"a run with no cases is named and left out of the agreement",
		[]domain.TryRow{run("1"), run("2", "a", "Pass", "b", "Fail"), run("3", "a", "Pass", "b", "Pass")},
		[]domain.TryAgreement{{
			Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"2", "3"}, Silent: []domain.TaskID{"1"}, Agree: 1, Cases: 2, SameCases: true,
			Differ: []domain.CaseWords{{Case: "b", Words: []string{"Fail", "Pass"}}},
		}},
	},
	{
		"two runs with no cases leave one reporting run and no agreement to count",
		[]domain.TryRow{run("1", "a", "Pass"), run("2"), run("3")},
		[]domain.TryAgreement{{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1"}, Silent: []domain.TaskID{"2", "3"}}},
	},
	{
		"fewer than two finished runs give no report",
		[]domain.TryRow{run("1", "a", "Pass"), stillGoing("5")},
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
			run("1", "a", "Pass"), withArm(run("2", "a", "Pass"), "base", "pr-1"),
			run("3", "a", "Pass"), withArm(run("4", "a", "Fail"), "base", "pr-1"),
		},
		[]domain.TryAgreement{
			{Input: "pr-1", Arm: "cand", Runs: []domain.TaskID{"1", "3"}, Agree: 1, Cases: 1, SameCases: true},
			{
				Input: "pr-1", Arm: "base", Runs: []domain.TaskID{"2", "4"}, Agree: 0, Cases: 1, SameCases: true,
				Differ: []domain.CaseWords{{Case: "a", Words: []string{"Pass", "Fail"}}},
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

func TestTwoWordsOfOneOutcomeAgreeAndWordsOfTwoOutcomesDiffer(t *testing.T) {
	for _, pair := range [][2]string{{"Fail", "Regression"}, {"Pass", "Same"}, {"Skipped", "Dropped"}} {
		agree := domain.TryAgreements([]domain.TryRow{run("1", "a", pair[0]), run("2", "a", pair[1])})
		if len(agree) != 1 || agree[0].Agree != 1 || len(agree[0].Differ) != 0 {
			t.Errorf("%s and %s: %+v", pair[0], pair[1], agree)
		}
	}
	differ := domain.TryAgreements([]domain.TryRow{run("1", "a", "Fail"), run("2", "a", "Blocked")})
	if len(differ) != 1 || differ[0].Agree != 0 || len(differ[0].Differ) != 1 {
		t.Errorf("Fail and Blocked: %+v", differ)
	}
}

func TestARunsCasesAreTheRowsOfItsReportsCaseTablesReadWithItsTasksWords(t *testing.T) {
	report := func(word string, words domain.ResultWords) []domain.CaseRow {
		return domain.CaseRows("## Wish list\n\n| Case | Steps | Result |\n|---|---|---|\n| `wish-save` | 1. Save | ❌ **"+word+"** |\n", words)
	}
	regression := domain.ResultWords{{Word: "Regression", Outcome: domain.OutcomeFail}}
	one := domain.TryRow{TryTask: domain.TryTask{Task: "1", Arm: domain.ArmCand, Case: "pr-1"}, Results: report("Fail", nil)}
	two := domain.TryRow{TryTask: domain.TryTask{Task: "2", Arm: domain.ArmCand, Case: "pr-1"}, Results: report("Regression", regression)}
	got := domain.TryAgreements([]domain.TryRow{one, two})
	if len(got) != 1 || got[0].Agree != 1 || got[0].Cases != 1 || !got[0].SameCases {
		t.Errorf("agreement = %+v", got)
	}
}
