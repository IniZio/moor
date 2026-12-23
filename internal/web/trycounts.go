package web

import (
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// compareCount is one count of a row, drawn the same way whatever it counts: a number with its noun, a link when it has
// an address, and a dash when the row does not know it. A count gets its link by being given an Href.
type compareCount struct {
	Noun  string
	N     int
	Known bool
	Href  string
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

// countsOf is the four counts of a row. Only the tasks of the arm link for now, to the arm's first task, where they
// show; a row whose arm no Try measured knows its tasks and nothing else.
func countsOf(row domain.TryRow) []compareCount {
	counts := []compareCount{{Noun: "task", N: row.Tasks, Known: true, Href: "/tasks/" + string(row.Task)}}
	made := []compareCount{{Noun: "commit"}, {Noun: "pull request"}, {Noun: "proposal"}}
	if m := row.Made; m != nil {
		for i, n := range []int{m.Commits(), m.Pulls(), len(m.Proposals)} {
			made[i].N, made[i].Known = n, true
		}
	}
	return append(counts, made...)
}

// everyMeasured says the page has rows and a Try measured each: nothing on it reached GitHub.
func everyMeasured(rows []domain.TryRow) bool {
	return len(rows) > 0 && !slices.ContainsFunc(rows, func(r domain.TryRow) bool { return !r.Measured() })
}

const reachedNothing = " Nothing here reached GitHub."
