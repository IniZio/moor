package conversation_test

import (
	"context"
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
	if conversation.TurnRecorded(up, must(svc.Report(ctx, "t1", up))) {
		t.Error("parts up called for the turn line")
	}
	end := task.Report{Kind: task.TurnEnded, Run: 1, Runner: "r1", Turn: 1}
	if !conversation.TurnRecorded(end, must(svc.Report(ctx, "t1", end))) {
		t.Error("a turn's end did not call for the turn line")
	}
	if conversation.TurnRecorded(end, must(svc.Report(ctx, "t1", end))) {
		t.Error("the same turn's end heard again called for the turn line again")
	}
}
