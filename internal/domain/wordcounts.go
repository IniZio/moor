package domain

import (
	"strconv"
	"strings"
)

// outcomeOrder is the order a saved task's pages name outcomes in: the one that needs the most attention first.
var outcomeOrder = []Outcome{OutcomeFail, OutcomeLook, OutcomeBlocked, OutcomePass, OutcomeSkip}

// WordCounts says how many of rows came out as each result word, in the task's own words, worst outcome first and
// words of one outcome in the order words lists them: "1 Regression · 12 Pass". It is empty for no row.
func WordCounts(rows []CaseRow, words ResultWords) string {
	words = words.OrDefault()
	n := map[string]int{}
	for _, r := range rows {
		n[r.Result]++
	}
	var parts []string
	for _, o := range outcomeOrder {
		for _, w := range words {
			if w.Outcome == o && n[w.Word] > 0 {
				parts = append(parts, strconv.Itoa(n[w.Word])+" "+w.Word)
			}
		}
	}
	return strings.Join(parts, " · ")
}

// WorstOutcome is the outcome of rows that needs the most attention, empty for no row.
func WorstOutcome(rows []CaseRow) Outcome {
	for _, o := range outcomeOrder {
		for _, r := range rows {
			if r.Outcome == o {
				return o
			}
		}
	}
	return ""
}
