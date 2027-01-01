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

// Answer is the agent's message that answers a segment of its log, which a turn's end posts in a chat thread: the id
// the log gives the message's row, and its words.
type Answer struct {
	ID   string
	Text string
}

// told is a row the agent's log told: a person's line, the agent's words, or a row of a tool call.
type told struct {
	seq    int64
	at     time.Time
	person bool
	// review says the person's line is the review prompt of a saved task's first version.
	review bool
	id     string
	words  string
	tool   bool
	// reply says the tool row is a completed call of the reply tool.
	reply bool
}

// segment is a person's line in the agent's log and what the log told after it, up to the next person's line.
type segment struct {
	review bool
	// last is the agent's last message, nil for none, and replied says a completed call of the reply tool is the last tool
	// row before it or a row after it: the agent said it already.
	last    *told
	replied bool
	reply   bool
}

func (s *segment) add(t told) {
	if t.tool {
		s.reply = t.reply
		if t.reply && s.last != nil {
			s.replied = true
		}
		return
	}
	s.last, s.replied = &t, s.reply
}

// answer is the segment's answer, when it has one whose row lies above seq after.
func (s segment) answer(after int64) (Answer, bool) {
	if s.review || s.last == nil || s.replied || s.last.seq <= after {
		return Answer{}, false
	}
	return Answer{ID: s.last.id, Text: s.last.words}, true
}

// Answers are the answers of the segments of the agent's log in rows below seq end, in the log's order, each whose
// message's row lies above seq after. A segment is a person's line, which the log tells of a line typed, an ask's answer
// or a line moor typed, and the rows after it up to the next one. Its answer is the agent's last message in it, unless a
// completed call of the reply tool is the last tool row before that message or comes after it. A segment the review prompt began has
// none. The rows are read in the log's own time, since a row whose save failed is sent again later.
func Answers(rows []EventRow, after, end int64) []Answer {
	var out []Answer
	var s segment
	for _, t := range toldIn(rows, end) {
		if !t.person {
			s.add(t)
			continue
		}
		if a, ok := s.answer(after); ok {
			out = append(out, a)
		}
		s = segment{review: t.review}
	}
	if a, ok := s.answer(after); ok {
		out = append(out, a)
	}
	return out
}

// toldIn are the rows below seq end that the agent's log told, in its own time when every one gives it, else in rows'
// order. A person's line right after the review note is the review prompt.
func toldIn(rows []EventRow, end int64) []told {
	var in []told
	review := false
	for _, r := range rows {
		if r.Seq >= end {
			break
		}
		if reviewSent(r) {
			review = true
		}
		if t, ok := toldOf(r); ok {
			t.review, review = t.person && review, review && !t.person
			in = append(in, t)
		}
	}
	if !slices.ContainsFunc(in, func(t told) bool { return t.at.IsZero() }) {
		slices.SortStableFunc(in, func(a, b told) int { return a.at.Compare(b.at) })
	}
	return in
}

// toldOf is r as a row the agent's log told, and whether it is one.
func toldOf(r EventRow) (told, bool) {
	if r.Kind == KindTool {
		var d ToolData
		if json.Unmarshal(r.Data, &d) != nil {
			return told{}, false
		}
		at := d.Started
		if !d.Ended.IsZero() {
			at = d.Ended
		}
		return told{seq: r.Seq, at: at, tool: true, reply: ReplyTool(d.Name) && d.Status == ToolCompleted}, true
	}
	var d MessageData
	if r.Kind != KindMessage || json.Unmarshal(r.Data, &d) != nil || d.Source != SourceTranscript || strings.TrimSpace(d.Text) == "" {
		return told{}, false
	}
	t := told{seq: r.Seq, at: d.At, person: d.Role == RolePerson, id: d.ID}
	if d.Role == RoleAgent {
		t.words = d.Text
	}
	return t, t.person || t.words != ""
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
