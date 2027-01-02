package web

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// maxRowText bounds the words of one row in a list: a message or a tool call can run to many pages. A row read whole by
// its number gives up to maxWholeRow, the longest line a person can type, which is the longest message moor keeps by hand.
const (
	maxRowText  = 2000
	maxWholeRow = maxTyped
)

const (
	defaultRows = 20
	maxRows     = 100
)

// foldRows leaves out the rows a newer one tells again: of one tool call's rows, and of those a setup line sends while it
// runs, only the newest stays, under its own number, so a read after any row still shows all that came since.
func foldRows(rows []domain.EventRow) []domain.EventRow {
	keys, newest, setups := make([]string, len(rows)), map[string]int{}, 0
	for i, r := range rows {
		switch phase, _ := phaseOf(r); {
		case r.Kind == domain.KindTool:
			keys[i] = toolKey(r)
		case phase == domain.PhaseSetupRunning:
			keys[i] = "setup " + strconv.Itoa(setups)
		case r.Kind == domain.KindBox, phase == domain.PhaseSetup, phase == domain.PhaseSetupFailed:
			setups++
		}
		newest[keys[i]] = i
	}
	var out []domain.EventRow
	for i, r := range rows {
		if keys[i] == "" || newest[keys[i]] == i {
			out = append(out, r)
		}
	}
	return out
}

// toolKey tells one tool call's rows from another's, empty for a row that names no call.
func toolKey(r domain.EventRow) string {
	var d domain.ToolData
	if json.Unmarshal(r.Data, &d) != nil || d.ID == "" {
		return ""
	}
	return "tool " + d.ID
}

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
func rowText(r domain.EventRow) string { return rowWords(r, false) }

// wholeRowText is rowText with the row's words whole, up to maxWholeRow, and the full text a tool call was given.
func wholeRowText(r domain.EventRow) string { return rowWords(r, true) }

func rowWords(r domain.EventRow, whole bool) string {
	head, body := rowParts(r, whole)
	text := fmt.Sprintf("%s\trow %d\t%s", r.At.UTC().Format(rowTimeLayout), r.Seq, r.Kind)
	if head != "" {
		text += "\t" + oneLine(head)
	}
	text += "\n"
	if strings.TrimSpace(body) != "" {
		if whole {
			return text + quotedCut(body, maxWholeRow, "") + "\n"
		}
		read, _ := json.Marshal(taskReadArgs{Task: string(r.Task), Row: r.Seq})
		text += quotedCut(body, maxRowText, "task_read "+string(read)) + "\n"
	}
	return text
}

// quotedCut is the one cut of the words moor shows: s quoted, to its first n characters. A cut is followed by a line of
// moor's own that says how many characters it left out and, when call is given, the call that reads them.
func quotedCut(s string, n int, call string) string {
	r := []rune(s)
	if len(r) <= n {
		return quoted(s)
	}
	more := "… " + commas(len(r)-n) + " more characters"
	if call != "" {
		more += ": " + call
	}
	return quoted(string(r[:n])) + "\n" + more
}

// commas writes n with a comma between each three digits.
func commas(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// rowParts splits a row into what moor says of it and the words written into it, whole when it is read by its number.
// A kind it does not read, or data it cannot read, gives neither.
func rowParts(r domain.EventRow, whole bool) (head, body string) {
	if read, ok := wholeReaders[r.Kind]; ok && whole {
		return read(r.Data)
	}
	if read, ok := rowReaders[r.Kind]; ok {
		return read(r.Data)
	}
	return "", ""
}

// wholeReaders are the kinds whose row holds more than a list shows: a tool call's title is one line and its detail is
// what the call was given.
var wholeReaders = map[domain.EventKind]func(json.RawMessage) (string, string){
	domain.KindTool: rowFrom(func(d domain.ToolData) (string, string) {
		return toolHead(d), strings.TrimSpace(d.Title + "\n" + d.Detail)
	}),
}

// toolHead is a tool call's name and how it stands, with how long it took when that is a second or more.
func toolHead(d domain.ToolData) string {
	head := d.Name + " " + d.Status
	if took := d.Ended.Sub(d.Started).Round(time.Second); !d.Started.IsZero() && took > 0 {
		head += " after " + took.String()
	}
	return head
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
	domain.KindTool: rowFrom(func(d domain.ToolData) (string, string) { return toolHead(d), d.Title }),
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
