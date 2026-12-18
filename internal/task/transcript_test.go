package task_test

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func row(t *testing.T, kind domain.EventKind, data any) domain.TranscriptRow {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return domain.TranscriptRow{Kind: kind, Data: b}
}

func TestTranscriptRowsAreWrittenOnceByTheirSourceIdAndAToolRowAgainForEachStatus(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	before := h.get(id)
	msg := row(t, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "hi", Source: domain.SourceTranscript, ID: "a1"})
	run := row(t, domain.KindTool, domain.ToolData{ID: "t1", Name: "Bash", Title: "Ran ls", Status: domain.ToolInProgress})
	end := row(t, domain.KindTool, domain.ToolData{ID: "t1", Name: "Bash", Title: "Ran ls", Status: domain.ToolCompleted})
	plan := row(t, domain.KindPlan, domain.PlanData{ID: "p1", Entries: []domain.PlanEntry{{Text: "x", Status: domain.ToolPending}}})
	h.ok(h.svc.RecordTranscript(h.ctx(), id, []domain.TranscriptRow{msg, run, msg, plan}))
	h.ok(h.svc.RecordTranscript(h.ctx(), id, []domain.TranscriptRow{msg, run, end, plan, end}))
	kinds := map[domain.EventKind]int{}
	for _, r := range h.mem.Events(id) {
		kinds[r.Kind]++
	}
	if kinds[domain.KindMessage] != 1 || kinds[domain.KindTool] != 2 || kinds[domain.KindPlan] != 1 {
		t.Fatalf("rows by kind %v", kinds)
	}
	if got := h.get(id); got.State != before.State {
		t.Fatalf("state %s -> %s", before.State, got.State)
	}
}

func TestATranscriptRowWithNoIdOrAnotherKindIsRefused(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	for _, r := range []domain.TranscriptRow{
		row(t, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "hi"}),
		row(t, domain.KindNote, domain.NoteData{Text: "x"}),
	} {
		if _, err := h.svc.RecordTranscript(h.ctx(), id, []domain.TranscriptRow{r}); err == nil {
			t.Errorf("row %s %s was taken", r.Kind, r.Data)
		}
	}
}
