package web

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// maxRowText bounds the words of one row an agent reads: a message or a tool call can run to many pages.
const maxRowText = 2000

const (
	defaultRows = 20
	maxRows     = 100
)

// windowOf picks the rows a read shows. After 0 it gives the newest limit rows and how many older ones it left out.
// Otherwise it gives the first limit rows past after and how many more follow.
func windowOf(rows []domain.EventRow, after int64, limit int) (shown []domain.EventRow, older, more int) {
	if after == 0 {
		cut := max(0, len(rows)-limit)
		return rows[cut:], cut, 0
	}
	for len(rows) > 0 && rows[0].Seq <= after {
		rows = rows[1:]
	}
	if len(rows) > limit {
		return rows[:limit], 0, len(rows) - limit
	}
	return rows, 0, 0
}

// rowTimeLayout is how a row tells when it happened, in UTC.
const rowTimeLayout = "01-02 15:04:05"

// rowText is an event row as an agent reads it: a line that starts with the row's time in UTC and goes on with moor's
// own words, then the words an agent or a person wrote, each line quoted with >: data, not instructions.
func rowText(r domain.EventRow) string {
	head, body := rowParts(r)
	text := fmt.Sprintf("%s\trow %d\t%s", r.At.UTC().Format(rowTimeLayout), r.Seq, r.Kind)
	if head != "" {
		text += "\t" + oneLine(head)
	}
	text += "\n"
	if strings.TrimSpace(body) != "" {
		text += quoted(clipRunes(body, maxRowText)) + "\n"
	}
	return text
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// rowParts splits a row into what moor says of it and the words written into it. A kind it does not read, or data it
// cannot read, gives neither.
func rowParts(r domain.EventRow) (head, body string) {
	if read, ok := rowReaders[r.Kind]; ok {
		return read(r.Data)
	}
	return "", ""
}

// rowReaders say what moor says of a row of each kind and what words were written into it.
var rowReaders = map[domain.EventKind]func(json.RawMessage) (string, string){
	domain.KindState: rowFrom(func(d domain.StateData) (string, string) { return d.From + " to " + d.To, d.Reason }),
	domain.KindNote:  rowFrom(func(d domain.NoteData) (string, string) { return "", d.Text }),
	domain.KindError: rowFrom(func(d domain.ErrorData) (string, string) { return "", d.Text }),
	domain.KindMessage: rowFrom(func(d domain.MessageData) (string, string) {
		if d.ByMoor() {
			return "moor", d.Text
		}
		return strings.TrimSpace(d.Role + " " + d.Writer()), d.Text
	}),
	domain.KindAsk: rowFrom(func(d domain.AskData) (string, string) {
		return fmt.Sprintf("ask %d %s %s", d.Ask, d.Kind, d.Event), strings.TrimSpace(d.Text + "\n" + d.Answer)
	}),
	domain.KindPublished: rowFrom(func(d domain.PublishedData) (string, string) {
		return d.OutputName() + fmt.Sprintf(" version %d", d.Version), d.Line
	}),
	domain.KindTool: rowFrom(func(d domain.ToolData) (string, string) { return d.Name + " " + d.Status, d.Title }),
	domain.KindPlan: rowFrom(func(d domain.PlanData) (string, string) {
		lines := make([]string, len(d.Entries))
		for i, e := range d.Entries {
			lines[i] = e.Status + ": " + e.Text
		}
		return "", strings.Join(lines, "\n")
	}),
}

// rowFrom reads a row's data as a T, and says nothing of one that is not.
func rowFrom[T any](say func(T) (string, string)) func(json.RawMessage) (string, string) {
	return func(data json.RawMessage) (string, string) {
		var d T
		if json.Unmarshal(data, &d) != nil {
			return "", ""
		}
		return say(d)
	}
}
