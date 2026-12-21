package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// queueRig is a portal with regression-check, which lists project-map, its running run 71, and a machine of four slots.
func queueRig(t *testing.T, dsn string) (*replica, *machineRig) {
	t.Helper()
	p := startReplica(t, dsn, "127.0.0.1:0")
	p.withRepos()
	for file, text := range map[string]string{"tasks/regression-check.yaml": checkSpec, "tasks/project-map.yaml": mapSpec} {
		if _, err := p.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Text: text, By: "Ken"}); err != nil {
			t.Fatal(err)
		}
	}
	run := fromSpec(seeded("71", 5, domain.Running, ""), "regression-check")
	run.SpecVersion = 1
	p.seed(run)
	m := enrol(t, p, "host-a")
	m.slots = 4
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	return p, m
}

func (p *replica) startMapFrom(input string) (domain.TaskID, string) {
	p.t.Helper()
	text, isErr := p.startTool("71", "project-map", input)
	rest, ok := strings.CutPrefix(text, "started task ")
	if isErr || !ok {
		p.t.Fatalf("start %q: error %v, text %q", input, isErr, text)
	}
	id, _, _ := strings.Cut(rest, " ")
	return domain.TaskID(id), text
}

func (p *replica) mapByHand() domain.TaskID {
	p.t.Helper()
	res := p.do(req{method: http.MethodPost, path: "/api/task-specs/project-map/run", person: "Ken", json: true, body: `{"input":"example-org/shop-web"}`})
	res.has(p.t, http.StatusOK)
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(res.body), &out); err != nil {
		p.t.Fatal(err)
	}
	return domain.TaskID(out.Task.ID)
}

func (p *replica) stays(t *testing.T, id domain.TaskID, state domain.State) {
	t.Helper()
	_, db := p.tasks()
	time.Sleep(400 * time.Millisecond)
	if got, _ := db.Load(context.Background(), id); got.State != state {
		t.Fatalf("task %s is %s after several placements, want %s", id, got.State, state)
	}
}

func TestAStartedTaskWaitsForTheRunAheadSaysWhyOnItsPageAndStartsWhenThatRunEnds(t *testing.T) {
	t.Parallel()
	p, m := queueRig(t, pgtest.SchemaDSN(t))
	_, db := p.tasks()
	first, _ := p.startMapFrom("need A")
	eventually(t, "the first map running", stateIs(t, db, first, domain.Running))
	second, said := p.startMapFrom("need B")
	if !strings.Contains(said, "queued behind project-map #"+string(first)+", which is working on this repository") {
		t.Errorf("the tool said %q, want the run it waits behind", said)
	}
	p.stays(t, second, domain.Queued)
	if again, _ := p.startTool("71", "project-map", "need B"); !strings.Contains(again, "task "+string(second)+" is running already") || !strings.Contains(again, "queued behind project-map #"+string(first)) {
		t.Errorf("the same start again said %q, want the waiting task and what holds it", again)
	}
	var out struct {
		Task struct {
			WaitingFor struct {
				Reason, Text string
				Tasks        []string
			} `json:"waiting_for"`
		}
	}
	res := p.do(get("Mia", "/api/tasks/"+string(second)))
	res.has(t, http.StatusOK)
	if err := json.Unmarshal([]byte(res.body), &out); err != nil {
		t.Fatal(err)
	}
	if w := out.Task.WaitingFor; w.Reason != "behind_run" || !strings.HasPrefix(w.Text, "Waiting for project-map #"+string(first)+" to end.") || len(w.Tasks) != 1 || w.Tasks[0] != string(first) {
		t.Errorf("waiting_for = %+v, want behind_run on the first map", w)
	}
	p.do(get("Mia", "/tasks/"+string(second))).has(t, http.StatusOK, "Waiting for project-map #"+string(first)+" to end", `href="/tasks/`+string(first)+`"`, "Another run of project-map is working on")
	p.do(get("Mia", "/tasks")).has(t, http.StatusOK, "Waiting for project-map #"+string(first)+" to end")

	close(m.sessions.end(string(first)))
	eventually(t, "the first map failed", stateIs(t, db, first, domain.Failed))
	eventually(t, "the second map running once the first ended", stateIs(t, db, second, domain.Running))
	if res := p.do(get("Mia", "/api/tasks/"+string(second))); strings.Contains(res.body, "behind_run") {
		t.Errorf("the second map still says it waits: %s", res.body)
	}
}

func TestARunStartedByHandAheadHoldsAStartedTaskUntilItIsStopped(t *testing.T) {
	t.Parallel()
	p, _ := queueRig(t, pgtest.SchemaDSN(t))
	svc, db := p.tasks()
	hand := p.mapByHand()
	eventually(t, "the run by hand running", stateIs(t, db, hand, domain.Running))
	started, said := p.startMapFrom("need A")
	if !strings.Contains(said, "queued behind project-map #"+string(hand)) {
		t.Errorf("the tool said %q, want the run by hand named", said)
	}
	p.stays(t, started, domain.Queued)
	if _, err := svc.Cancel(context.Background(), hand); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the started task running once the run by hand was stopped", stateIs(t, db, started, domain.Running))
}

func TestStartedTasksTakeTurnsInTheOrderTheyWereStarted(t *testing.T) {
	t.Parallel()
	p, m := queueRig(t, pgtest.SchemaDSN(t))
	_, db := p.tasks()
	hand := p.mapByHand()
	eventually(t, "the run by hand running", stateIs(t, db, hand, domain.Running))
	b, _ := p.startMapFrom("need B")
	c, _ := p.startMapFrom("need C")
	d, _ := p.startMapFrom("need D")
	p.stays(t, b, domain.Queued)
	p.stays(t, c, domain.Queued)
	p.stays(t, d, domain.Queued)
	close(m.sessions.end(string(hand)))
	eventually(t, "the first started task running", stateIs(t, db, b, domain.Running))
	p.stays(t, c, domain.Queued)
	p.stays(t, d, domain.Queued)
	close(m.sessions.end(string(b)))
	eventually(t, "the second started task running", stateIs(t, db, c, domain.Running))
	p.stays(t, d, domain.Queued)
	close(m.sessions.end(string(c)))
	eventually(t, "the third started task running", stateIs(t, db, d, domain.Running))
}

func TestAWaitingStartedTaskStillWaitsAfterThePortalRestartsAndStartsWhenTheRunAheadEnds(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p, m := queueRig(t, dsn)
	_, db := p.tasks()
	hand := p.mapByHand()
	eventually(t, "the run by hand running", stateIs(t, db, hand, domain.Running))
	started, _ := p.startMapFrom("need A")
	p.stays(t, started, domain.Queued)
	addr := p.addr
	p.stop()
	again := startReplica(t, dsn, addr)
	eventually(t, "the runner linked again", func() bool { return again.machines("Mia")[m.id].State == "linked" })
	again.stays(t, started, domain.Queued)
	close(m.sessions.end(string(hand)))
	eventually(t, "the started task running once the run ahead ended", stateIs(t, db, started, domain.Running))
}
