package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Root is the message a chat thread began with, where the answers of its task go: the origin of the thread's first line.
// Nil for a thread on no chat surface, such as a pull request on GitHub, whose comments may be read by anyone.
func (t Thread) Root() *Origin {
	if t.Line == nil || t.Line.Origin == nil || t.Line.Origin.Surface != SurfaceSlack {
		return nil
	}
	return t.Line.Origin
}

// Turn is what the rows of one turn of a task say about the answer the turn owes its thread.
type Turn struct {
	// Line names the turn's answer. Its ReplyKey is the one claim every try at that answer makes.
	Line string
	// Before is the seq of the note that ended the turn before, 0 for the first turn.
	Before int64
	// Reply is the newest reply posted in the turn, nil when none was.
	Reply *MessageData
	// Typed is the first line a person typed in the portal in the turn, nil when none was: a turn that began with an ask's
	// answer or a line moor typed has none.
	Typed *MessageData
	// Last is what the agent last said in the turn, empty when it said nothing.
	Last string
}

// ReadTurn reads one turn of the task id, in run run, from rows: the turn still going, or, with ended, the newest one that
// has ended. A turn is every row after the note of the turn before it, up to its own end.
func ReadTurn(id TaskID, run int64, rows []EventRow, ended bool) Turn {
	var ends []int
	for i, r := range rows {
		if turnEnded(r) {
			ends = append(ends, i)
		}
	}
	from, to := 0, len(rows)
	if n := len(ends); ended && n > 0 {
		to = ends[n-1] + 1
		if n > 1 {
			from = ends[n-2] + 1
		}
	} else if n > 0 {
		from = ends[n-1] + 1
	}
	t := Turn{Line: TurnLine(id, run, 0)}
	if from > 0 {
		t.Before = rows[from-1].Seq
		t.Line = TurnLine(id, run, t.Before)
	}
	out := LinesOut(rows)
	for _, r := range rows[from:to] {
		t.read(r, out)
	}
	return t
}

func (t *Turn) read(r EventRow, out map[string]bool) {
	var d MessageData
	if r.Kind != KindMessage || json.Unmarshal(r.Data, &d) != nil {
		return
	}
	switch {
	case d.Role == RoleAgent && d.Source == SourceReply:
		t.Reply = &d
	case d.Role == RoleAgent && d.Source == SourceTranscript && strings.TrimSpace(d.Text) != "":
		t.Last = d.Text
	case d.Role == RolePerson && d.Source == SourceTyped && d.Origin == nil && d.By != "" && t.Typed == nil && (d.Held == "" || d.Held == HeldStart || out[d.ID]):
		t.Typed = &d
	}
}

// TurnLine names the answer of the turn that follows the turn note with seq before, in run run of task id, as the line
// ReplyKey and a failed reply's note name.
func TurnLine(id TaskID, run, before int64) string {
	return fmt.Sprintf("turn-%s-%d-%d", id, run, before)
}

// quoteMax is the most characters of a typed line that a quote repeats.
const quoteMax = 300

// Quote is the line a person typed in the portal as a quote that opens the answer to it, with who typed it and where: the
// thread reads whole for people who never saw the portal.
func Quote(d MessageData) string {
	text := strings.TrimSpace(d.Text)
	if runes := []rune(text); len(runes) > quoteMax {
		text = string(runes[:quoteMax]) + "…"
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	lines[len(lines)-1] += "  — " + d.Writer() + ", typed in moor"
	return strings.Join(lines, "\n")
}
