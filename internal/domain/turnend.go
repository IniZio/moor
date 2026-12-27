package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// ReplyTool tells whether name is moor's reply tool as the agent's log names a call of it. Only Claude Code's log is read
// today, and it names an MCP tool mcp__<server>__<tool>. A harness with no reader tells no calls.
func ReplyTool(name string) bool { return name == "mcp__moor__reply" }

// TurnEnd is what the rows between two turn notes tell of the turn the second note closed.
type TurnEnd struct {
	// Last is the agent's last message the log told, empty for none.
	Last string
	// Replied says a call of the reply tool completed in the stretch of the log that holds Last.
	Replied bool
	// Review says moor sent the review prompt of a saved task's first version, which began this turn.
	Review bool
}

// logged is a row the agent's log told, at the time the log gives it: a person's line, the agent's words, or a call of
// the reply tool that completed.
type logged struct {
	at     time.Time
	person bool
	words  string
	reply  bool
}

// EndOfTurn reads the turn that the turn note at seq end closed, whose turn before closed at seq prev, from rows. The
// runner sends a turn's log rows before the session line that writes its note, so they lie between the two notes, and
// each row lies between one pair only. They are read in the log's own time, since a watch that opens again sends late
// rows. The first line of the next turn can be told before this turn's note, so Last and Replied come from one stretch:
// from the newest person's line before Last to the first one after it. A reply call outside it counts for no turn, and
// its turn posts its last words too: an extra line in the thread, never a lost one.
func EndOfTurn(rows []EventRow, prev, end int64) TurnEnd {
	var te TurnEnd
	var in []logged
	for _, r := range rows {
		if r.Seq <= prev || r.Seq >= end {
			continue
		}
		te.Review = te.Review || reviewSent(r)
		if l, ok := loggedOf(r); ok {
			in = append(in, l)
		}
	}
	if !slices.ContainsFunc(in, func(l logged) bool { return l.at.IsZero() }) {
		slices.SortStableFunc(in, func(a, b logged) int { return a.at.Compare(b.at) })
	}
	last, from, to := stretch(in)
	if last >= 0 {
		te.Last = in[last].words
	}
	te.Replied = slices.ContainsFunc(in[from:to], func(l logged) bool { return l.reply })
	return te
}

// stretch is the index of the agent's last words in in, -1 for none, and the bounds of the stretch around them: from
// the newest person's line before them to the first one after. With no words the stretch is all of in.
func stretch(in []logged) (last, from, to int) {
	last = lastIndex(in, func(l logged) bool { return l.words != "" })
	if last < 0 {
		return -1, 0, len(in)
	}
	person := func(l logged) bool { return l.person }
	from, to = lastIndex(in[:last], person)+1, len(in)
	if i := slices.IndexFunc(in[last+1:], person); i >= 0 {
		to = last + 1 + i
	}
	return last, from, to
}

func lastIndex(in []logged, match func(logged) bool) int {
	for i := len(in) - 1; i >= 0; i-- {
		if match(in[i]) {
			return i
		}
	}
	return -1
}

// loggedOf is r as a row the agent's log told, and whether it is one.
func loggedOf(r EventRow) (logged, bool) {
	if r.Kind == KindTool {
		var d ToolData
		if json.Unmarshal(r.Data, &d) != nil || !ReplyTool(d.Name) || d.Status != ToolCompleted {
			return logged{}, false
		}
		return logged{at: cmpTime(d.Ended, d.Started), reply: true}, true
	}
	var d MessageData
	if r.Kind != KindMessage || json.Unmarshal(r.Data, &d) != nil || d.Source != SourceTranscript || strings.TrimSpace(d.Text) == "" {
		return logged{}, false
	}
	l := logged{at: d.At, person: d.Role == RolePerson}
	if d.Role == RoleAgent {
		l.words = d.Text
	}
	return l, l.person || l.words != ""
}

func cmpTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	return a
}

// reviewSent tells whether r is the note that moor sent a review prompt, which it does only between turns.
func reviewSent(r EventRow) bool {
	var n NoteData
	if r.Kind != KindNote || json.Unmarshal(r.Data, &n) != nil {
		return false
	}
	phase, _ := NotePhase(n.Text)
	return phase == PhaseReview
}
