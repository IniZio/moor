package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// logged counts a task's rows of each kind that a harness's log tells, by kind.
func logged(db interface {
	EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error)
}, id domain.TaskID,
) map[domain.EventKind]int {
	rows, _ := db.EventsAfter(context.Background(), id, 0, 1000)
	out := map[domain.EventKind]int{}
	for _, r := range rows {
		if r.Kind == domain.KindMessage || r.Kind == domain.KindTool || r.Kind == domain.KindPlan {
			out[r.Kind]++
		}
	}
	return out
}

func TestTheRunnerTellsTheClaudeLogAsRowsWhileTheAgentWorksAndAtTheEndWithoutMovingTheTask(t *testing.T) {
	t.Parallel()
	log, err := os.ReadFile("../../internal/adapter/transcript/testdata/claude_items.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.host.harness, m.host.transcript = "claude", string(log)
	m.run(t, p.addr)
	id := p.startTask("Fix the title")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	m.sessions.turn(string(id)) <- struct{}{}
	// 3 messages (the person's, two of the agent's), 7 tool rows (5 calls, 2 of them ended), and 1 plan.
	want := map[domain.EventKind]int{domain.KindMessage: 3, domain.KindTool: 7, domain.KindPlan: 1}
	eventually(t, "the log's rows while the agent works", func() bool {
		got := logged(db, id)
		return got[domain.KindMessage] == 3 && got[domain.KindTool] == 7 && got[domain.KindPlan] == 1
	})
	if got, _ := db.Load(context.Background(), id); got.State != domain.Running {
		t.Errorf("the task is %s, want it still running", got.State)
	}
	rows, _ := db.EventsAfter(context.Background(), id, 0, 1000)
	for _, r := range rows {
		var d domain.ToolData
		if r.Kind == domain.KindTool && json.Unmarshal(r.Data, &d) == nil && d.ID == "toolu_bash" && d.Status == domain.ToolFailed && d.Title != "Ran go test ./..." {
			t.Errorf("tool row %s", r.Data)
		}
	}
	close(m.sessions.end(string(id)))
	eventually(t, "the task ended", stateIs(t, db, id, domain.Failed))
	if got := logged(db, id); got[domain.KindMessage] != want[domain.KindMessage] || got[domain.KindTool] != want[domain.KindTool] || got[domain.KindPlan] != want[domain.KindPlan] {
		t.Errorf("rows %v after the end, want %v: a second read adds nothing", got, want)
	}
}
