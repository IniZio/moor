package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func endTask(id domain.TaskID) req {
	return req{method: http.MethodPost, path: "/api/tasks/" + string(id) + "/end", person: "Mia", headers: map[string]string{"Sec-Fetch-Site": "same-origin"}}
}

func boxIs(m *machineRig, id domain.TaskID, want string) func() bool {
	return func() bool { return m.host.box(string(id)) == want }
}

func boxRowStopped(t *testing.T, p *replica, id domain.TaskID) bool {
	t.Helper()
	_, db := p.tasks()
	rows, err := db.EventsAfter(context.Background(), id, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range domain.BoxStatesOf(rows) {
		if b.Name == domain.MainBox {
			return b.State == domain.BoxStopped
		}
	}
	return false
}

func boxReq(id domain.TaskID, token string) req {
	return req{method: http.MethodPost, path: "/internal/tasks/" + string(id) + "/box", headers: map[string]string{"Authorization": "Bearer " + token}}
}

func TestADoneTasksBoxStopsAndAMessageLeavesItForTheNextCommandToStart(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", func(c *config) { c.keepWindow = time.Hour })
	_, db := p.tasks()
	id, m := runningTask(t, p)
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"started"`)
	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the done task's Box stopped and said so", func() bool {
		return boxIs(m, id, "exited")() && len(notesOf(t, p, id, domain.PhaseBoxStopped)) == 1 && boxRowStopped(t, p, id)
	})
	if !m.host.holds(string(id)) || stateIs(t, db, id, domain.Done)() == false {
		t.Fatal("stopping the Box took the task or its other containers")
	}
	p.do(get("Mia", "/tasks/"+string(id)+"/activity")).has(t, http.StatusOK, "Box stopped. It starts again when you send a message.")

	boxAtType := make(chan string, 4)
	m.sessions.onTyped(func(string) { boxAtType <- m.host.box(string(id)) })
	p.do(inputAs("Mia", id, "go on")).has(t, http.StatusNoContent)
	if got := <-boxAtType; got != "exited" {
		t.Fatalf("the message reached the session with the Box %q, want it left stopped", got)
	}
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, "go on")
	eventually(t, "the agent starting on the message reopened the task", stateIs(t, db, id, domain.Running))
	p.do(boxReq(id, p.taskToken("other"))).has(t, http.StatusUnauthorized)
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"started"`, `"restarted":true`)
	if got := m.host.box(string(id)); got != "running" {
		t.Fatalf("the command's Box start left the Box %q", got)
	}
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"running"`)
	p.do(inputAs("Mia", id, "and again")).has(t, http.StatusNoContent)
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, "go on\nand again")

	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the reopened task's Box stopped again at done", boxIs(m, id, "exited"))
}

func TestAPortalRestartStopsTheBoxOfATaskThatEndedWhileNoTickRan(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p := startReplica(t, dsn, "127.0.0.1:0", func(c *config) { c.linkTick = time.Hour })
	_, db := p.tasks()
	id, m := runningTask(t, p)
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"started"`)
	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the task done", stateIs(t, db, id, domain.Done))
	if got := m.host.box(string(id)); got != "running" {
		t.Fatalf("with no tick the Box is %q", got)
	}
	p.stop()
	startReplica(t, dsn, p.addr)
	eventually(t, "the restarted portal stopped the done task's Box", boxIs(m, id, "exited"))
}
