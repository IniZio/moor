package domain

import "testing"

func TestWordCountsNameTheTasksOwnWordsWorstOutcomeFirst(t *testing.T) {
	words := ResultWords{{"Pass", OutcomePass}, {"Regression", OutcomeFail}, {"Already failing", OutcomeSkip}, {"Looks off", OutcomeLook}}
	rows := []CaseRow{
		{Case: "a", Result: "Pass", Outcome: OutcomePass},
		{Case: "b", Result: "Pass", Outcome: OutcomePass},
		{Case: "c", Result: "Regression", Outcome: OutcomeFail},
		{Case: "d", Result: "Already failing", Outcome: OutcomeSkip},
		{Case: "e", Result: "Looks off", Outcome: OutcomeLook},
	}
	if got, want := WordCounts(rows, words), "1 Regression · 1 Looks off · 2 Pass · 1 Already failing"; got != want {
		t.Errorf("WordCounts = %q, want %q", got, want)
	}
	if got := WordCounts(nil, words); got != "" {
		t.Errorf("WordCounts of no row = %q, want none", got)
	}
}

func TestWordCountsUseTheDefaultWordsForATaskThatListsNone(t *testing.T) {
	rows := []CaseRow{{Case: "a", Result: "Blocked", Outcome: OutcomeBlocked}, {Case: "b", Result: "Pass", Outcome: OutcomePass}}
	if got, want := WordCounts(rows, nil), "1 Blocked · 1 Pass"; got != want {
		t.Errorf("WordCounts = %q, want %q", got, want)
	}
}

func TestWorstOutcomeIsTheOneThatNeedsTheMostAttention(t *testing.T) {
	row := func(o Outcome) CaseRow { return CaseRow{Case: "x", Outcome: o} }
	for _, c := range []struct {
		rows []CaseRow
		want Outcome
	}{
		{nil, ""},
		{[]CaseRow{row(OutcomePass), row(OutcomeSkip)}, OutcomePass},
		{[]CaseRow{row(OutcomePass), row(OutcomeBlocked), row(OutcomeLook)}, OutcomeLook},
		{[]CaseRow{row(OutcomeBlocked), row(OutcomeFail), row(OutcomePass)}, OutcomeFail},
		{[]CaseRow{row(OutcomeSkip)}, OutcomeSkip},
	} {
		if got := WorstOutcome(c.rows); got != c.want {
			t.Errorf("WorstOutcome = %q, want %q", got, c.want)
		}
	}
}
