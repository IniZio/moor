package task_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func TestALineHeldAtTheQueueIsKeptUntilTheRunnerNotesItOut(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Queued)
	h.ok(h.svc.RecordMessage(h.ctx(), id, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "skip it", Source: domain.SourceTyped, ID: "line-a", Held: domain.HeldStart}))
	if held := domain.HeldLines(h.mem.Events(id)); len(held) != 1 || held[0].ID != "line-a" {
		t.Fatalf("held %+v", held)
	}
	if got := h.get(id); got.State != domain.Queued {
		t.Fatalf("state %s", got.State)
	}
	id = h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.RecordMessage(h.ctx(), id, domain.MessageData{Role: domain.RolePerson, Text: "skip it", Source: domain.SourceTyped, ID: "line-b", Held: domain.HeldScreen}))
	h.ok(h.svc.Report(h.ctx(), id, task.Report{Kind: task.Noted, Run: h.get(id).Run, Text: domain.NoteText(domain.PhaseLineOut, "line-b")}))
	if held := domain.HeldLines(h.mem.Events(id)); len(held) != 0 {
		t.Fatalf("held after the runner noted it out: %+v", held)
	}
}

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
