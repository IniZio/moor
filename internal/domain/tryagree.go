package domain

import (
	"fmt"
	"slices"
	"strings"
)

// CaseWords is one case id's result word in each run of a group, in run order, empty in a run that lacks the id.
type CaseWords struct {
	Case  string   `json:"case"`
	Words []string `json:"words"`
}

// TryAgreement is how steady one input's runs on one arm were: of the case ids every run reported, how many got one
// result word in all of them, and which ids differed or were not in every run.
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
}

func (a TryAgreement) Totals() string {
	same := "no"
	if a.SameCases {
		same = "yes"
	}
	return fmt.Sprintf("%d of %d cases agree in %d runs · same cases selected: %s", a.Agree, a.Cases, len(a.Runs), same)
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
	words, ids, tabled := wordsOf(runs)
	if len(runs) < 2 || !tabled {
		return TryAgreement{}, false
	}
	a := TryAgreement{SameCases: true}
	for _, r := range runs {
		a.Runs = append(a.Runs, r.Task)
	}
	for _, id := range ids {
		a.add(id, words)
	}
	return a, true
}

// wordsOf reads each run's result words and the ids in the order they first appear. Tabled says some run's summary
// holds a results table at all.
func wordsOf(runs []TryRow) (words []map[string]string, ids []string, tabled bool) {
	for _, r := range runs {
		tabled = tabled || len(r.Results) > 0
		got, order := wordsOfRun(r.Results)
		words = append(words, got)
		for _, id := range order {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return words, ids, tabled
}

func wordsOfRun(rows []ResultRow) (words map[string]string, ids []string) {
	words = map[string]string{}
	for _, row := range rows {
		if _, dup := words[row.Case]; !dup && countsForAgreement(row) {
			words[row.Case] = row.Result
			ids = append(ids, row.Case)
		}
	}
	return words, ids
}

// countsForAgreement leaves out a case drafted in the run, a launch row and a row with no id or no result word.
func countsForAgreement(row ResultRow) bool {
	return row.Result != "" && row.Result != "new" && row.Case != "" && !strings.HasPrefix(row.Case, "launch-")
}

func (a *TryAgreement) add(id string, words []map[string]string) {
	got := make([]string, len(words))
	whole, one := true, true
	for i, w := range words {
		got[i] = w[id]
		whole = whole && got[i] != ""
		one = one && got[i] == got[0]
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
