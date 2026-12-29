package main

import (
	"context"
	"net/http"
	"strings"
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

func boxRowIs(t *testing.T, p *replica, id domain.TaskID, want domain.BoxState) bool {
	t.Helper()
	_, db := p.tasks()
	rows, err := db.EventsAfter(context.Background(), id, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range domain.BoxStatesOf(rows) {
		if b.Name == domain.MainBox {
			return b.State == want
		}
	}
	return false
}

func boxReq(id domain.TaskID, token string) req {
	return req{method: http.MethodPost, path: "/internal/tasks/" + string(id) + "/box", headers: map[string]string{"Authorization": "Bearer " + token}}
}

func TestADoneTasksBoxSleepsAndWakesAsItWasOnceAMessageRunsTheTask(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", func(c *config) { c.keepWindow = time.Hour })
	_, db := p.tasks()
	id, m := runningTask(t, p)
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"started"`)
	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the done task's Box asleep and said so", func() bool {
		return boxIs(m, id, "paused")() && len(notesOf(t, p, id, domain.PhaseBoxAsleep)) == 1 && boxRowIs(t, p, id, domain.BoxAsleep)
	})
	if !m.host.holds(string(id)) || stateIs(t, db, id, domain.Done)() == false {
		t.Fatal("putting the Box to sleep took the task or its other containers")
	}
	p.do(get("Mia", "/tasks/"+string(id)+"/activity")).has(t, http.StatusOK, "Box asleep with everything in it kept. A message wakes it.")

	boxAtType := make(chan string, 4)
	m.sessions.onTyped(func(string) { boxAtType <- m.host.box(string(id)) })
	p.do(inputAs("Mia", id, "go on")).has(t, http.StatusNoContent)
	if got := <-boxAtType; got != "paused" {
		t.Fatalf("the message reached the session with the Box %q, want it still asleep", got)
	}
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, "go on")
	eventually(t, "the agent starting on the message reopened the task", stateIs(t, db, id, domain.Running))
	eventually(t, "the reopened task's Box woken and ready", func() bool { return boxIs(m, id, "running")() && boxRowIs(t, p, id, domain.BoxReady) })
	p.do(boxReq(id, p.taskToken("other"))).has(t, http.StatusUnauthorized)
	woken := p.do(boxReq(id, p.taskToken(string(id))))
	woken.has(t, http.StatusOK, `"box":"running"`)
	if strings.Contains(woken.body, `"restarted":true`) {
		t.Fatalf("the woken Box reads as restarted: %s", woken.body)
	}
	p.do(inputAs("Mia", id, "and again")).has(t, http.StatusNoContent)
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, "go on\nand again")

	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the reopened task's Box asleep again at done", boxIs(m, id, "paused"))
}

func TestAPortalRestartSleepsTheBoxOfATaskThatEndedWhileNoTickRan(t *testing.T) {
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
	eventually(t, "the restarted portal put the done task's Box to sleep", boxIs(m, id, "paused"))
}
