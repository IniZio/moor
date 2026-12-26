package main

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

func TestAMessageToADoneTaskWhoseContainersAreGoneStartsItAgainWithTheMessageAfterThePrompt(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", func(c *config) { c.keepWindow = time.Millisecond })
	_, db := p.tasks()
	id, m := runningTask(t, p)
	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the containers released", func() bool { return !m.host.holds(string(id)) })
	page := "/tasks/" + string(id) + "/activity"
	p.do(get("Mia", page)).has(t, http.StatusOK, `<form id="msg"`,
		`placeholder="Message claude to start it again"`, "A message starts it again, and claude reads the conversation so far first. Files it never pushed are gone.")

	var mu sync.Mutex
	var typed []string
	m.sessions.onTyped(func(text string) {
		mu.Lock()
		defer mu.Unlock()
		typed = append(typed, text)
	})
	p.do(messageFrom("Mia", id, "also add a test")).has(t, http.StatusOK, `id="notes"`,
		"Sent. Task #"+string(id)+" starts again; claude reads the conversation so far, then your line.")
	eventually(t, "the task running again", stateIs(t, db, id, domain.Running))
	eventually(t, "the line typed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(typed, "also add a test")
	})
	mu.Lock()
	got := slices.Clone(typed)
	mu.Unlock()
	if want := []string{runner.ReopenLine, "also add a test"}; !slices.Equal(got, want) {
		t.Errorf("typed into the second session %q, want the reopen line then the line %q", got, want)
	}
	if n := m.host.launches(string(id)); n != 2 {
		t.Errorf("%d launches, want a second one", n)
	}
	p.do(get("Mia", page)).has(t, http.StatusOK, "also add a test", "Reopened by Mia. claude reads the conversation so far, then this line.")
}
