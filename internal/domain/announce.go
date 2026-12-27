package domain

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// NotifySink is a place beyond the portal that a saved task's results are told in.
type NotifySink string

const NotifySlack NotifySink = "slack"

// SlackAppSecret is the organisation secret that holds the Slack app's app-level token, which lets moor hear mentions.
const SlackAppSecret = "slack-app"

// SlackNotConnected begins why the portal's link to Slack is not open. SlackNoToken goes on from it while the
// organisation has set no slack-app secret, and SlackUnreadableToken while the secret does not open. SlackUnreachable is
// what a replica keeps while it lost its socket and Slack does not answer it: another replica may hold one then, so it
// says no more than that.
const (
	SlackNotConnected    = "Slack is not connected: "
	SlackNoToken         = "there is no app-level token"
	SlackUnreadableToken = "the app-level token saved cannot be read, so someone must save it again"
	SlackUnreachable     = "Slack cannot be reached from a moor server, and moor keeps trying"
)

// NotifySinks are the sinks a spec's notify key may name.
var NotifySinks = []NotifySink{NotifySlack}

// ToDo is what a row of the outcome asks of a person, as a channel counts it, and empty for an outcome a channel is
// not told of.
func (o Outcome) ToDo() string {
	switch o {
	case OutcomeFail:
		return "to fix"
	case OutcomeLook:
		return "to check"
	case OutcomePass, OutcomeBlocked, OutcomeSkip:
	}
	return ""
}

// TableRow is a case row with each cell of its table row as plain text, the Result cell as its word.
type TableRow struct {
	CaseRow
	Cells []string
}

// CaseTable is the case rows of a document under the header of the first case table that holds one.
type CaseTable struct {
	Header []string
	Rows   []TableRow
}

// ReadCaseTable reads the rows of doc's case tables that have an id and one of words, with their cells.
func ReadCaseTable(doc string, words ResultWords) CaseTable {
	var t CaseTable
	for _, r := range readCases(doc, words).rows {
		if r.Case == "" || !r.known {
			continue
		}
		if t.Header == nil {
			t.Header = r.header
		}
		t.Rows = append(t.Rows, TableRow{CaseRow: r.CaseRow, Cells: r.cells})
	}
	return t
}

// plainCells is a table row's cells as plain text, as many as the header has, the last one the row's result word.
func plainCells(cells []string, width int, word string) []string {
	out := make([]string, width)
	for i := range out {
		if i < len(cells) {
			out[i] = plainText(cells[i])
		}
	}
	out[width-1] = word
	return out
}

// Untold keeps the rows of now that ask something of a person and whose case no row of before that asked something
// holds, so a case a channel was told of on the run before is not told again.
func Untold(now, before []TableRow) []TableRow {
	told := map[string]bool{}
	for _, r := range before {
		if r.Outcome.ToDo() != "" {
			told[r.Case] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(now), func(r TableRow) bool { return r.Outcome.ToDo() == "" || told[r.Case] })
}

// Announcement is what a repository's channel is told of a task of Spec that ended: the rows a person must act on
// that it was not told of before, under Header, or, with Failure set, why the task failed with no result. URL is
// the task's page.
type Announcement struct {
	Repo    Repo
	Spec    SpecName
	URL     string
	Header  []string
	Rows    []TableRow
	Failure string
}

// Tally counts the rows by what each asks of a person, as "2 to fix, 1 to check", fixes first.
func (a Announcement) Tally() string {
	var parts []string
	for _, o := range []Outcome{OutcomeFail, OutcomeLook} {
		n := 0
		for _, r := range a.Rows {
			if r.Outcome == o {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+o.ToDo())
		}
	}
	return strings.Join(parts, ", ")
}

// ParseNotifySinks reads a spec's notify list, refusing a sink it does not know or one named twice.
func ParseNotifySinks(names []string) ([]NotifySink, error) {
	var out []NotifySink
	for _, n := range names {
		s := NotifySink(n)
		switch {
		case !slices.Contains(NotifySinks, s):
			return nil, fmt.Errorf("%w: notify %q is not one of %s", ErrBadTaskSpec, n, sinkList())
		case slices.Contains(out, s):
			return nil, fmt.Errorf("%w: notify %q is listed twice", ErrBadTaskSpec, n)
		}
		out = append(out, s)
	}
	return out, nil
}

func sinkList() string {
	names := make([]string, len(NotifySinks))
	for i, s := range NotifySinks {
		names[i] = string(s)
	}
	return strings.Join(names, ", ")
}
