package domain

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Root is the message a chat thread began with, where the answers of its task go: the origin of the thread's first line.
// Nil for a thread on no chat surface, such as a pull request on GitHub, whose comments may be read by anyone.
func (t Thread) Root() *Origin {
	if t.Line == nil || t.Line.Origin == nil || !ChatSurface(t.Line.Origin.Surface) {
		return nil
	}
	return t.Line.Origin
}

// TurnRow tells whether r may have begun a turn of its task: a person's line, typed in moor, written outside it or read
// back from the agent's log, or the note that a held line went in.
func TurnRow(r EventRow) bool {
	if r.Kind == KindMessage {
		var d MessageData
		return json.Unmarshal(r.Data, &d) == nil && d.Role == RolePerson
	}
	var n NoteData
	if r.Kind != KindNote || json.Unmarshal(r.Data, &n) != nil {
		return false
	}
	phase, id := NotePhase(n.Text)
	return phase == PhaseLineOut && id != ""
}

// TurnBegin is the line that began a turn of a task, which names the turn's one answer in its thread.
type TurnBegin struct {
	// Line names the answer: ReplyKey(Line) is the one claim every try at it makes. A line written outside moor is named
	// by its own id, so a turn it began has the claim of the reply to it.
	Line string
	// Seq is the seq of the row that began the turn, 0 when no row did.
	Seq int64
	// Typed is the line a person typed in moor that began the turn, nil when another line began it.
	Typed *MessageData
	// Mention is the line written outside moor that began the turn, nil when another line began it.
	Mention *MessageData
	// Echo is the agent's log's copy of the line, empty when the turn holds none.
	Echo string
}

// Reviews tells whether the turn began with t's review prompt, which moor typed for a saved task's first version.
func (b TurnBegin) Reviews(t Task) bool {
	prompt := strings.TrimSpace(t.ReviewPrompt)
	return prompt != "" && strings.TrimSpace(b.Echo) == prompt
}

// began is a row that may have begun a turn: a line that went in, at the seq of the row that says so.
type began struct {
	seq  int64
	line *MessageData
	at   int64
	id   string
	echo bool
}

// BeganTurn reads the line that began a turn of task id from rows, newest first, as TurnRows gives them. Without ended
// it is the turn going on: the newest line that went in. With ended it is the turn the newest turn note ended, whose
// turn before ended at seq prev: the newest copy the agent's log made of a line after prev. The log and the turn notes
// come from the runner in order, while a line typed in moor lands beside them in any order, so only a copy says which
// turn a line began. A copy is named by the line it copies, the reply tool reads that line before its copy lands, and
// so the reply and the turn's end name one answer.
func BeganTurn(id TaskID, rows []EventRow, ended bool, prev int64) TurnBegin {
	in := beganIn(rows)
	pick := pickBegan(in, ended, prev)
	if pick < 0 {
		return TurnBegin{Line: string(id) + "-0"}
	}
	b := in[pick]
	if !b.echo {
		return b.begin(id)
	}
	if o, ok := copied(in[pick+1:], b); ok {
		got := o.begin(id)
		got.Echo = b.line.Text
		return got
	}
	return TurnBegin{Line: string(id) + "-" + b.id, Seq: b.seq, Echo: b.line.Text}
}

// pickBegan is the index in in, newest first, of the line that began the turn BeganTurn reads, -1 for none: the newest
// copy after prev of a turn that ended, else the newest line.
func pickBegan(in []began, ended bool, prev int64) int {
	for i, b := range in {
		if !ended || (b.echo && b.seq > prev) {
			return i
		}
	}
	if len(in) > 0 {
		return 0
	}
	return -1
}

// copied is the newest line of older that the log's copy echo copies, and whether there is one.
func copied(older []began, echo began) (began, bool) {
	for _, o := range older {
		if !o.echo && strings.TrimSpace(o.line.Line()) == strings.TrimSpace(echo.line.Text) {
			return o, true
		}
	}
	return began{}, false
}

// beganIn are the lines of rows, newest first, that went in: a line typed at once, a held line its note says went in,
// and the log's copy of a line. A line moor typed with no row of its own, such as an ask's answer, has only its copy.
func beganIn(rows []EventRow) []began {
	held := heldIn(rows)
	var in []began
	for _, r := range rows {
		if b, ok := beganOf(r, held); ok {
			in = append(in, b)
		}
	}
	return in
}

// heldIn are the held lines of rows by id.
func heldIn(rows []EventRow) map[string]began {
	held := map[string]began{}
	for _, r := range rows {
		var d MessageData
		if r.Kind == KindMessage && json.Unmarshal(r.Data, &d) == nil && d.Held != "" && d.ID != "" {
			held[d.ID] = began{line: &d, at: r.Seq, id: d.ID}
		}
	}
	return held
}

// beganOf is r as a line that went in, and whether it is one.
func beganOf(r EventRow, held map[string]began) (began, bool) {
	if r.Kind == KindNote {
		var n NoteData
		if json.Unmarshal(r.Data, &n) != nil {
			return began{}, false
		}
		phase, line := NotePhase(n.Text)
		b, ok := held[line]
		b.seq = r.Seq
		return b, ok && phase == PhaseLineOut
	}
	var d MessageData
	if r.Kind != KindMessage || json.Unmarshal(r.Data, &d) != nil || d.Role != RolePerson {
		return began{}, false
	}
	if d.Source == SourceTranscript {
		return began{seq: r.Seq, line: &d, id: d.ID, echo: true}, true
	}
	return began{seq: r.Seq, line: &d, at: r.Seq, id: d.ID}, d.Held == ""
}

// begin is the turn b began, named by its line's id, or by the seq of its row for a line typed with none.
func (b began) begin(task TaskID) TurnBegin {
	t := TurnBegin{Seq: b.seq}
	switch {
	case b.line.Origin != nil:
		t.Line, t.Mention = b.line.ID, b.line
		return t
	case b.id != "":
		t.Line = string(task) + "-" + b.id
	default:
		t.Line = string(task) + "-" + strconv.FormatInt(b.at, 10)
	}
	if b.line.By != "" {
		t.Typed = b.line
	}
	return t
}
