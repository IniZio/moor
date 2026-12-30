package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestARowIsFoundByTheFieldsOfItsKind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	task := mustCreate(t, s, newTask("t1", "r1"))
	data, err := json.Marshal(domain.ToolData{ID: "toolu_1", Name: "Bash", Status: domain.ToolInProgress})
	if err != nil {
		t.Fatal(err)
	}
	next := task
	next.LastSeq = task.LastSeq + 1
	if _, err := s.Save(ctx, domain.TaskWrite{Task: next, Events: []domain.EventRow{{Task: task.ID, Seq: next.LastSeq, At: time.Now(), Kind: domain.KindTool, Data: data}}}); err != nil {
		t.Fatal(err)
	}
	for match, want := range map[string]bool{
		`{"id":"toolu_1"}`:                        true,
		`{"id":"toolu_1","status":"in_progress"}`: true,
		`{"id":"toolu_1","status":"completed"}`:   false,
		`{"id":"toolu_2"}`:                        false,
	} {
		got, err := s.HasRow(ctx, task.ID, domain.KindTool, json.RawMessage(match))
		if err != nil || got != want {
			t.Errorf("match %s: %v, %v, want %v", match, got, err, want)
		}
	}
	if got, err := s.HasRow(ctx, task.ID, domain.KindMessage, json.RawMessage(`{"id":"toolu_1"}`)); err != nil || got {
		t.Errorf("a row of another kind was found: %v, %v", got, err)
	}
}
