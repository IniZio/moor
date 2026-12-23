package web

import (
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// compareCount is one count of a row, drawn the same way whatever it counts: a number with its noun, a link when it has
// an address, and a dash when the row does not know it. A count gets its link by being given an Href, and countsOf gives
// one to each count above zero.
type compareCount struct {
	Noun  string
	N     int
	Known bool
	Href  string
}

// countNouns are the four counts of a row in the order of its columns, each with the panel of the Try tab where what it
// counts is shown.
var countNouns = []struct{ Noun, Panel string }{
	{"task", "arm-tasks"},
	{"commit", "arm-made"},
	{"pull request", "arm-made"},
	{"proposal", "arm-proposals"},
}

// Kind names the count the way a page and a test find it: its noun, plural.
func (c compareCount) Kind() string { return c.Noun + "s" }

// Word is the noun that follows the number, in the form that number takes.
func (c compareCount) Word() string {
	if c.N == 1 {
		return c.Noun
	}
	return c.Kind()
}

// countsOf is the four counts of a row. Each count above zero links to its panel on the Try tab of the first task of the
// row's arm; a count of zero, and a count the row does not know, has no address. A row whose arm no Try measured knows its
// tasks and nothing else, and its link goes to the tab the task page opens on, which has no Try tab to show.
func countsOf(row domain.TryRow) []compareCount {
	ns := []int{row.Tasks, 0, 0, 0}
	known := []bool{true, false, false, false}
	if m := row.Made; m != nil {
		ns[1], ns[2], ns[3] = m.Commits(), m.Pulls(), len(m.Proposals)
		known[1], known[2], known[3] = true, true, true
	}
	counts := make([]compareCount, len(countNouns))
	for i, c := range countNouns {
		counts[i] = compareCount{Noun: c.Noun, N: ns[i], Known: known[i]}
		if known[i] && ns[i] > 0 {
			counts[i].Href = "/tasks/" + string(row.Task) + "/try#" + c.Panel
		}
	}
	return counts
}

// everyMeasured says the page has rows and a Try measured each: nothing on it reached GitHub.
func everyMeasured(rows []domain.TryRow) bool {
	return len(rows) > 0 && !slices.ContainsFunc(rows, func(r domain.TryRow) bool { return !r.Measured() })
}

const reachedNothing = " Nothing here reached GitHub."
