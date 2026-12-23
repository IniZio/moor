package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var sumsT0 = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

func sumsAt(min int) time.Time { return sumsT0.Add(time.Duration(min) * time.Minute) }

// armTaskAt is a finished task of a Try made at minute from and ended at minute to, of the arm run.
func armTaskAt(id, arm string, from, to int) domain.Task {
	t := armOf(id, arm, false)
	t.State, t.CreatedAt, t.EndedAt = domain.Done, sumsAt(from), sumsAt(to)
	return t
}

// startedInArm is armTaskAt for a task that the task parent started.
func startedInArm(id, arm string, parent domain.TaskID, from, to int) domain.Task {
	t := armTaskAt(id, arm, from, to)
	ctx, _ := json.Marshal(domain.TaskStartContext{Parent: parent, Saved: "Project map"})
	t.Event = &domain.Event{Source: domain.TaskSource, Group: domain.TaskStartGroup(id), Rev: domain.Revision("task-" + id), Context: ctx}
	return t
}

func sumsState(at time.Time, from, to domain.State, reason string) domain.EventRow {
	data, _ := json.Marshal(domain.StateData{From: from.String(), To: to.String(), Reason: reason})
	return domain.EventRow{At: at, Kind: domain.KindState, Data: data}
}

type sumsRow struct {
	Case, Arm, Task, Verdict string
	Steps                    *int
	Tokens                   *int64
	Model                    string
	Minutes                  *float64
	Asks, Refusals, Tasks    int
}

// keepSums stores what the tasks spent: usage, and the asks and the refused requests it counts.
func keepSums(t *testing.T, r *tryRig) {
	t.Helper()
	db, ctx := r.app.store(), context.Background()
	for id, u := range map[domain.TaskID]domain.Usage{
		"101": {Steps: 10, Tokens: 100, Model: "model-a"}, "102": {Steps: 5, Tokens: 50, Model: "model-b"}, "103": {Steps: 7, Tokens: 70, Model: "model-a"},
	} {
		if err := db.KeepUsage(ctx, id, u); err != nil {
			t.Fatal(err)
		}
	}
	keepAsks(t, r, "101", "a")
	keepAsks(t, r, "102", "b", "c")
	keepRefusals(t, r, "101", 3)
	keepRefusals(t, r, "102", 1)
}

func keepAsks(t *testing.T, r *tryRig, id domain.TaskID, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, err := r.app.store().AddAsk(context.Background(), domain.Ask{Task: id, Key: key, Kind: domain.AskQuestion, Text: "Which?", Delivery: domain.AnswerDue}); err != nil {
			t.Fatal(err)
		}
	}
}

// keepRefusals records n refusals of one request of the task, which the store counts on one row.
func keepRefusals(t *testing.T, r *tryRig, id domain.TaskID, n int) {
	t.Helper()
	hit := domain.BlockedHit{Task: id, Proxy: domain.BoxProxy, Host: "example.test", Port: 443, Method: "GET", Path: "/", At: sumsAt(7)}
	for range n {
		if err := r.app.store().RecordBlocked(context.Background(), hit); err != nil {
			t.Fatal(err)
		}
	}
}

// tryRowsOf starts Try 1 over the tasks and reads the rows of its JSON.
func tryRowsOf(t *testing.T, r *tryRig, tasks ...domain.TryTask) []sumsRow {
	t.Helper()
	start := domain.TryStart{Spec: "Dependency check", N: 1, Change: domain.HomeRefs{Ref: "tighter-prompt", BaseRef: "main"}}
	if _, err := r.app.store().AddTry(context.Background(), domain.HomeTry{TryStart: start, By: "Mia", Tasks: tasks}); err != nil {
		t.Fatal(err)
	}
	var got struct{ Rows []sumsRow }
	if err := json.Unmarshal([]byte(r.as(homeWriter).call(get("", "/api/tries/1")).body), &got); err != nil {
		t.Fatal(err)
	}
	return got.Rows
}

func near(m *float64, want float64) bool { return m != nil && math.Abs(*m-want) < 1e-6 }

func TestARowOfATryAddsUpTheTasksItsArmStartedAndLeavesOutTheTimeItWaitedForThem(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	r.app.seed(armTaskAt("101", "101", 0, 20), startedInArm("102", "101", "101", 5, 15), armTaskAt("103", "103", 0, 8))
	// 101 starts at minute 1, waits for 102 from 6 to 15, and ends at 20: 19 minutes less 9. 102 works 10. 103 works 6.
	r.app.play("101",
		sumsState(sumsAt(1), domain.Queued, domain.Starting, "a machine took it"),
		sumsState(sumsAt(6), domain.Running, domain.Waiting, domain.ReasonWaitsForStarted),
		sumsState(sumsAt(15), domain.Waiting, domain.Running, domain.ReasonStartsEnded),
		sumsState(sumsAt(20), domain.Running, domain.Done, "the agent ended"),
	)
	r.app.play("103", sumsState(sumsAt(2), domain.Queued, domain.Starting, "a machine took it"), sumsState(sumsAt(8), domain.Running, domain.Done, "the agent ended"))
	keepSums(t, r)
	rows := tryRowsOf(t, r, domain.TryTask{Task: "101", Arm: "cand", Case: "example-org/shop-web"}, domain.TryTask{Task: "103", Arm: "base", Case: "example-org/shop-web"})
	if len(rows) != 2 {
		t.Fatalf("rows %+v, want one per arm", rows)
	}
	cand, base := rows[0], rows[1]
	if cand.Arm != "cand" || cand.Task != "101" || cand.Tasks != 2 || cand.Model != "model-a" {
		t.Errorf("the candidate row is %+v, want arm cand of task 101 with 2 tasks and the first task's model-a", cand)
	}
	if cand.Steps == nil || *cand.Steps != 15 || cand.Tokens == nil || *cand.Tokens != 150 {
		t.Errorf("candidate steps %v and tokens %v, want 15 and 150: both tasks added", cand.Steps, cand.Tokens)
	}
	if cand.Asks != 3 || cand.Refusals != 4 {
		t.Errorf("candidate asks %d and refusals %d, want 3 and 4: 1 and 2, 3 and 1", cand.Asks, cand.Refusals)
	}
	if !near(cand.Minutes, 20) {
		t.Errorf("candidate minutes %v, want 20: 10 of the first task and 10 of the started one, not the 9 it waited", cand.Minutes)
	}
	if base.Arm != "base" || base.Tasks != 1 || *base.Steps != 7 || *base.Tokens != 70 || base.Asks != 0 || base.Refusals != 0 || !near(base.Minutes, 6) {
		t.Errorf("the base row is %+v, want one task as before: 7 steps, 70 tokens, none asked or refused, 6 minutes", base)
	}
	r.as(homeWriter).call(get("", "/tries/1")).has(t, http.StatusOK)
}

func TestARowOfATryStaysUnknownWhileATaskItsArmStartedRuns(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	running := startedInArm("112", "111", "111", 5, 0)
	running.State, running.EndedAt = domain.Running, time.Time{}
	r.app.seed(armTaskAt("111", "111", 0, 20), running)
	rows := tryRowsOf(t, r, domain.TryTask{Task: "111", Arm: "cand", Case: "example-org/shop-web"})
	if len(rows) != 1 || rows[0].Tasks != 2 || rows[0].Minutes != nil {
		t.Errorf("rows %+v, want one row of 2 tasks with minutes not known while the started task runs", rows)
	}
}
