package domain

import (
	"fmt"
	"slices"
	"strings"
)

// outcomeOf says what a result word means for the pull request, so that two words for one outcome agree: a case that
// failed on head reads Fail when the run did not drive the base and Regression when it did. Already failing also failed
// on head but not because of the change, so it stays its own outcome. A word not listed is its own outcome.
var outcomeOf = map[string]string{
	"failed":     "failed",
	"regression": "failed",
}

// draftedSuffix marks a test drafted in the run, which a stored case no longer carries.
const draftedSuffix = " (new)"

func outcome(word string) string {
	if o, ok := outcomeOf[word]; ok {
		return o
	}
	return word
}

// CaseWords is one case id's result (the whole Result cell) in each run of a group, in run order, empty in a run that
// lacks the id.
type CaseWords struct {
	Case  string   `json:"case"`
	Words []string `json:"words"`
}

// TryAgreement is how steady one input's runs on one arm were: of the case ids every run in Runs reported, how many got
// one result word in all of them, and which ids differed or were missing in some. Silent holds the runs with no cases.
type TryAgreement struct {
	Input string   `json:"input"`
	Arm   string   `json:"arm"`
	Runs  []TaskID `json:"runs"`
	// Cases counts the ids present in every run and Agree those among them with one word in every run.
	Agree int `json:"agree"`
	Cases int `json:"cases"`
	// SameCases says every run reported the same ids.
	SameCases bool        `json:"same_cases"`
	Differ    []CaseWords `json:"differ,omitempty"`
	Silent    []TaskID    `json:"silent,omitempty"`
}

// Totals leaves out the counts when fewer than two runs reported cases.
func (a TryAgreement) Totals() string {
	var parts []string
	if len(a.Runs) >= 2 {
		parts = append(parts, fmt.Sprintf("%d of %d cases agree in %d runs", a.Agree, a.Cases, len(a.Runs)))
	}
	if n := len(a.Silent); n == 1 {
		parts = append(parts, "1 run reported no cases")
	} else if n > 1 {
		parts = append(parts, fmt.Sprintf("%d runs reported no cases", n))
	}
	if len(a.Runs) >= 2 {
		same := "no"
		if a.SameCases {
			same = "yes"
		}
		parts = append(parts, "same cases selected: "+same)
	}
	return strings.Join(parts, " · ")
}

// TryAgreements reports each input and arm of the rows that has two or more finished runs and a results table in
// some run's summary, in the order the groups first appear.
func TryAgreements(rows []TryRow) []TryAgreement {
	type group struct{ input, arm string }
	var order []group
	runs := map[group][]TryRow{}
	for _, r := range rows {
		if r.Minutes < 0 {
			continue
		}
		g := group{r.Case, string(r.Arm)}
		if _, ok := runs[g]; !ok {
			order = append(order, g)
		}
		runs[g] = append(runs[g], r)
	}
	var out []TryAgreement
	for _, g := range order {
		if a, ok := agreementOf(runs[g]); ok {
			a.Input, a.Arm = g.input, g.arm
			out = append(out, a)
		}
	}
	return out
}

// agreementOf compares the runs of one group, false when fewer than two ran or none holds a results table.
func agreementOf(runs []TryRow) (TryAgreement, bool) {
	a, words, ids, tabled := readRuns(runs)
	if len(runs) < 2 || !tabled {
		return TryAgreement{}, false
	}
	if len(a.Runs) < 2 {
		return a, true
	}
	a.SameCases = true
	for _, id := range ids {
		a.add(id, words)
	}
	return a, true
}

// readRuns splits the runs into those that reported cases and those that did not. Tabled says some summary holds a table.
func readRuns(runs []TryRow) (a TryAgreement, words []map[string]string, ids []string, tabled bool) {
	for _, r := range runs {
		tabled = tabled || len(r.Results) > 0
		got, order := wordsOfRun(r.Results)
		if len(got) == 0 {
			a.Silent = append(a.Silent, r.Task)
			continue
		}
		a.Runs = append(a.Runs, r.Task)
		words = append(words, got)
		for _, id := range order {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return a, words, ids, tabled
}

func wordsOfRun(rows []ResultRow) (words map[string]string, ids []string) {
	words = map[string]string{}
	for _, row := range rows {
		id := strings.TrimSuffix(row.Case, draftedSuffix)
		if _, dup := words[id]; !dup && !notACase(row) {
			words[id] = row.Result
			ids = append(ids, id)
		}
	}
	return words, ids
}

// notACase says a row is not a case: one drafted in the run and not yet run (the cell is just "new"), the push-cases
// row, a launch row (one per app surface that did not start), or a row with no id or no result.
func notACase(row ResultRow) bool {
	return row.Result == "" || row.Result == "new" || row.Case == "" || row.Case == "push-cases" ||
		strings.HasPrefix(row.Case, "launch-")
}

func (a *TryAgreement) add(id string, words []map[string]string) {
	got := make([]string, len(words))
	whole, one := true, true
	for i, w := range words {
		got[i] = w[id]
		whole = whole && got[i] != ""
		one = one && outcome(got[i]) == outcome(got[0])
	}
	if whole {
		a.Cases++
	}
	if whole && one {
		a.Agree++
		return
	}
	a.SameCases = a.SameCases && whole
	a.Differ = append(a.Differ, CaseWords{Case: id, Words: got})
}
