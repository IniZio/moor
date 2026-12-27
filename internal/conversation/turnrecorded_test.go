package conversation_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

func TestOnlyATurnsEndRecordedNowCallsForTheTurnLine(t *testing.T) {
	ctx := context.Background()
	svc := task.New(tasktest.NewMemory(), tasktest.NewClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)), task.Config{TimeLimit: time.Hour})
	must := func(out task.Outcome, err error) task.Outcome {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	must(svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "add the export", By: "ann"}))
	must(svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"}))
	up := task.Report{Kind: task.PartsUp, Run: 1, Runner: "r1"}
	if _, ok := conversation.TurnRecorded(up, must(svc.Report(ctx, "t1", up))); ok {
		t.Error("parts up called for the turn line")
	}
	end := task.Report{Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 1}
	out := must(svc.Report(ctx, "t1", end))
	seq, ok := conversation.TurnRecorded(end, out)
	if !ok {
		t.Fatal("a turn's end did not call for the turn line")
	}
	var note domain.NoteData
	for _, r := range out.Events {
		if r.Seq == seq {
			_ = json.Unmarshal(r.Data, &note)
		}
	}
	if note.Text != domain.NoteText(domain.PhaseTurn, "1") {
		t.Errorf("seq %d holds the note %q, want the turn's own note", seq, note.Text)
	}
	if _, ok := conversation.TurnRecorded(end, must(svc.Report(ctx, "t1", end))); ok {
		t.Error("the same turn's end heard again called for the turn line again")
	}
}
