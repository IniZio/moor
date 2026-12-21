package task_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestANoteIsAddedToTheTasksRowsAndChangesNothingElse(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Evented, domain.Running)
	before, n := h.get(id), len(h.mem.Events(id))
	h.ok(h.svc.RecordNote(h.ctx(), id, domain.NoteText(domain.PhaseTaskStarted, "#9 Project map")))
	rows := h.mem.Events(id)
	if len(rows) != n+1 || rows[n].Kind != domain.KindNote {
		t.Fatalf("rows %d, want one more note than %d", len(rows), n)
	}
	var d domain.NoteData
	if err := json.Unmarshal(rows[n].Data, &d); err != nil || d.Text != "started task: #9 Project map" {
		t.Errorf("note %q, %v", d.Text, err)
	}
	if got := h.get(id); got.State != before.State || got.Deadline != before.Deadline {
		t.Errorf("task moved from %+v to %+v", before, got)
	}
}
