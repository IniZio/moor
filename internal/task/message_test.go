package task_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestARecordedMessageIsARowAndMovesNothing(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	before := h.get(id)
	h.ok(h.svc.RecordMessage(h.ctx(), id, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "go on", Source: domain.SourceTyped}))
	rows := h.mem.Events(id)
	last := rows[len(rows)-1]
	var d domain.MessageData
	if last.Kind != domain.KindMessage || json.Unmarshal(last.Data, &d) != nil || d.By != "Mia" || d.Text != "go on" {
		t.Fatalf("last row = %+v %s", last.Kind, last.Data)
	}
	if got := h.get(id); got.State != before.State {
		t.Fatalf("state %s -> %s", before.State, got.State)
	}
}
