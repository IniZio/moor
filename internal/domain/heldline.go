package domain

import "encoding/json"

// HeldLine is a line a person typed that has not gone in yet: ID names it in the note of PhaseLineOut, and Waits says
// what it waits for, HeldStart or HeldScreen.
type HeldLine struct {
	ID    string
	Text  string
	Waits string
}

// LinesOut are the ids of the held lines the rows' notes say went in.
func LinesOut(rows []EventRow) map[string]bool {
	out := map[string]bool{}
	for _, r := range rows {
		var n NoteData
		if r.Kind != KindNote || json.Unmarshal(r.Data, &n) != nil {
			continue
		}
		if phase, id := NotePhase(n.Text); phase == PhaseLineOut && id != "" {
			out[id] = true
		}
	}
	return out
}

// LinesOwed are the held lines after the newest row that queued the task: those of its newest run.
func LinesOwed(rows []EventRow) []HeldLine {
	for i := len(rows) - 1; i >= 0; i-- {
		var d StateData
		if rows[i].Kind == KindState && json.Unmarshal(rows[i].Data, &d) == nil && d.To == Queued.String() {
			return HeldLines(rows[i+1:])
		}
	}
	return HeldLines(rows)
}

// HeldLines are the lines a person typed that are held and not gone in yet, in the order they were typed.
func HeldLines(rows []EventRow) []HeldLine {
	out := LinesOut(rows)
	var held []HeldLine
	for _, r := range rows {
		var d MessageData
		if r.Kind != KindMessage || json.Unmarshal(r.Data, &d) != nil {
			continue
		}
		if d.Role == RolePerson && d.Held != "" && d.ID != "" && !out[d.ID] {
			held = append(held, HeldLine{ID: d.ID, Text: d.Line(), Waits: d.Held})
		}
	}
	return held
}
