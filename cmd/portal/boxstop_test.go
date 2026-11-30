package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

func endTask(id domain.TaskID) req {
	return req{method: http.MethodPost, path: "/api/tasks/" + string(id) + "/end", person: "Mia", headers: map[string]string{"Sec-Fetch-Site": "same-origin"}}
}

func boxIs(m *machineRig, id domain.TaskID, want string) func() bool {
	return func() bool { return m.host.box(string(id)) == want }
}

func TestADoneTasksBoxStopsAndAMessageStartsItBeforeTheAgentGetsIt(t *testing.T) {
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", func(c *config) { c.keepWindow = time.Hour })
	_, db := p.tasks()
	id, m := runningTask(t, p)
	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the done task's Box stopped and said so", func() bool {
		return boxIs(m, id, "exited")() && len(notesOf(t, p, id, domain.PhaseBoxStopped)) == 1
	})
	if !m.host.holds(string(id)) || stateIs(t, db, id, domain.Done)() == false {
		t.Fatal("stopping the Box took the task or its other containers")
	}
	p.do(get("Mia", "/tasks/"+string(id))).has(t, http.StatusOK, "Box stopped. It starts again when you send a message.")

	boxAtType := make(chan string, 4)
	m.sessions.onTyped(func(string) { boxAtType <- m.host.box(string(id)) })
	p.do(inputAs("Mia", id, "go on")).has(t, http.StatusNoContent)
	if got := <-boxAtType; got != "running" {
		t.Fatalf("the message reached the session with the Box %q, want it started first", got)
	}
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, web.BoxRestarted+" go on")
	if !stateIs(t, db, id, domain.Running)() {
		t.Fatal("the message did not reopen the task")
	}
	p.do(inputAs("Mia", id, "and again")).has(t, http.StatusNoContent)
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, "go on\nand again")

	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the reopened task's Box stopped again at done", boxIs(m, id, "exited"))
}

func TestAPortalRestartStopsTheBoxOfATaskThatEndedWhileNoTickRan(t *testing.T) {
	dsn := pgtest.SchemaDSN(t)
	p := startReplica(t, dsn, "127.0.0.1:0", func(c *config) { c.linkTick = time.Hour })
	_, db := p.tasks()
	id, m := runningTask(t, p)
	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the task done", stateIs(t, db, id, domain.Done))
	if got := m.host.box(string(id)); got != "running" {
		t.Fatalf("with no tick the Box is %q", got)
	}
	p.stop()
	startReplica(t, dsn, p.addr)
	eventually(t, "the restarted portal stopped the done task's Box", boxIs(m, id, "exited"))
}
