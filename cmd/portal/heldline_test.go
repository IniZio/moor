package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestALineTypedWhileTheTaskIsQueuedGoesInAfterThePromptAndItsNoteClears(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	id := p.startTask("Fix the checkout")
	page := "/tasks/" + string(id)
	p.do(get("Mia", page)).has(t, http.StatusOK, `<form id="msg"`, `placeholder="Message the agent. It reads it once it starts."`)
	p.do(messageFrom("Mia", id, "skip the legacy package")).has(t, http.StatusNoContent)
	p.do(get("Mia", page)).has(t, http.StatusOK, "skip the legacy package", `<small class="mo-held-note">claude has not started yet. Your line goes out once it has.</small>`)

	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	eventually(t, "the held line out", func() bool { return len(notesOf(t, p, id, domain.PhaseLineOut)) > 0 })
	screen := p.do(get("Mia", "/api/tasks/"+string(id)+"/screen"))
	screen.has(t, http.StatusOK, "skip the legacy package")
	if body := screen.body; strings.Count(body, "skip the legacy package") != 1 {
		t.Fatalf("the held line went in other than once: %q", body)
	}
	after := p.do(get("Mia", page))
	after.has(t, http.StatusOK, "skip the legacy package")
	after.lacks(t, "mo-held-note")
}

func TestALineHeldForADialogLosesItsNoteOnceItGoesIn(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	id, m := runningTask(t, p)
	m.sessions.mu.Lock()
	m.sessions.blocked = true
	m.sessions.mu.Unlock()
	p.do(messageFrom("Mia", id, "review your result")).has(t, http.StatusNoContent)
	m.sessions.mu.Lock()
	m.sessions.blocked = false
	m.sessions.mu.Unlock()
	m.sessions.turn(string(id)) <- struct{}{}
	eventually(t, "the held line out", func() bool { return len(notesOf(t, p, id, domain.PhaseLineOut)) > 0 })
	p.do(get("Mia", "/tasks/"+string(id))).lacks(t, "mo-held-note")
}
