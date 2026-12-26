package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// messageFrom is what the message box posts: a form, through htmx.
func messageFrom(person string, id domain.TaskID, text string) req {
	return req{
		method: http.MethodPost, path: "/api/tasks/" + string(id) + "/input", person: person, form: url.Values{"text": {text}},
		headers: map[string]string{"HX-Request": "true", "Sec-Fetch-Site": "same-origin"},
	}
}

// seedEnded saves a task that went through its setup and then reached state, ended ago before now and keeping its
// containers for a day.
func (a *app) seedEnded(id string, state domain.State, ago time.Duration) {
	a.t.Helper()
	task := seeded(id, 0, domain.Queued, "Mia")
	task.Runner = "build-1"
	task.EndedAt = time.Now().Add(-ago).UTC().Truncate(time.Second)
	task.KeepUntil = task.EndedAt.Add(24 * time.Hour)
	a.seed(task)
	a.play(id,
		stateRow(t0, "", "queued", "started by Mia"),
		stateRow(t0.Add(6*time.Second), "queued", "starting", "slot taken on build-1"),
		noteRow(t0.Add(10*time.Second), "desk up: build-1"),
		noteRow(t0.Add(20*time.Second), "box up: box:dev"),
		noteRow(t0.Add(25*time.Second), "checked out: main at 5f0e2b1"),
		stateRow(t0.Add(31*time.Second), "starting", "running", "desk, box and proxy up"),
		stateRow(t0.Add(40*time.Second), "running", state.String(), "ended"),
	)
}

// dropRunner takes the machine off a task, as a failure before any session leaves it.
func (a *app) dropRunner(id string) {
	a.t.Helper()
	db := a.store()
	task, err := db.Load(context.Background(), domain.TaskID(id))
	if err != nil {
		a.t.Fatal(err)
	}
	task.Runner = ""
	if _, err := db.Save(context.Background(), domain.TaskWrite{Task: task}); err != nil {
		a.t.Fatal(err)
	}
}

func TestAMessageSentFromSummaryReachesTheSessionAndReopensADoneTask(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", func(c *config) { c.keepWindow = time.Hour })
	_, db := p.tasks()
	id, m := runningTask(t, p)
	page := "/tasks/" + string(id) + "/activity"
	live := p.do(get("Mia", page))
	live.has(t, http.StatusOK, `<form id="msg"`, `hx-post="/api/tasks/`+string(id)+`/input"`, `placeholder="Message claude"`, `name="text"`)
	live.lacks(t, "It starts again where it stopped.")

	p.do(endTask(id)).has(t, http.StatusOK)
	eventually(t, "the task done", stateIs(t, db, id, domain.Done))
	for _, path := range []string{page, "/tasks/" + string(id) + "/setup"} {
		p.do(get("Mia", path)).has(t, http.StatusOK, `<form id="msg"`, `placeholder="Message claude to start it again"`, "Its Box is kept until")
	}

	p.do(messageFrom("Mia", id, "also add a test")).has(t, http.StatusOK, `id="notes"`, "Task #"+string(id)+" runs again once claude starts on it; a new publish makes the next version.")
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, "also add a test")
	eventually(t, "the message reopened the task", stateIs(t, db, id, domain.Running))
	if !m.host.holds(string(id)) {
		t.Fatal("the session went with the message")
	}
	p.do(messageFrom("Mia", id, "and one more")).has(t, http.StatusNoContent)
	p.do(get("Mia", "/api/tasks/"+string(id)+"/screen")).has(t, http.StatusOK, "also add a test\nand one more")
	p.do(messageFrom("Mia", id, "  ")).has(t, http.StatusUnprocessableEntity, "Type something to send.")
}

func TestAMessageForABlockedAgentSaysItWaitsForTheDialog(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	id, m := runningTask(t, p)
	m.sessions.mu.Lock()
	m.sessions.blocked = true
	m.sessions.mu.Unlock()
	p.do(messageFrom("Mia", id, "review your result")).has(t, http.StatusNoContent)
	p.do(get("Mia", "/tasks/"+string(id))).has(t, http.StatusOK, "review your result", `<small class="mo-held-note">claude is not ready for input. Your line goes out once it is.</small>`)
}

func TestAMessageIsRefusedWhileSomeoneElseHasTheKeyboard(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	id, _ := runningTask(t, p)
	mia := dialTerm(t, p.addr, id, "Mia", "steer")
	if n := notice(t, mia); n.Seat != "steer" || n.Holder != "Mia" {
		t.Fatalf("Mia's first notice %+v", n)
	}
	anaWatches(t, p, id, mia)
	refused := p.do(messageFrom("Ana", id, "from the box"))
	refused.has(t, http.StatusConflict, `id="notes"`, "Mia has the keyboard.")
	if refused.header.Get("HX-Reswap") != "none" {
		t.Errorf("the refusal would replace the message box: %v", refused.header)
	}
	screen := p.do(get("Mia", "/api/tasks/"+string(id)+"/screen"))
	screen.has(t, http.StatusOK)
	screen.lacks(t, "from the box")
	p.do(messageFrom("Mia", id, "from the holder")).has(t, http.StatusNoContent)
}

func TestADoneTaskWhoseContainersAreGoneTakesAMessageAndACancelledOneOffersReRun(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.seedEnded("1", domain.Done, 3*24*time.Hour)
	a.seedEnded("2", domain.Cancelled, time.Hour)
	a.seedEnded("3", domain.Failed, time.Hour)
	a.dropRunner("3")
	gone := "Re-run starts it again with the same input."
	for _, path := range []string{"/tasks/1/activity", "/tasks/1/setup"} {
		a.do(get("Mia", path)).has(t, http.StatusOK, `<form id="msg"`, `placeholder="Message the agent to start it again"`, "A message starts it again, and the agent reads the conversation so far first. Files it never pushed are gone.")
	}
	cancelled := a.do(get("Mia", "/tasks/2/activity"))
	cancelled.has(t, http.StatusOK, `<div id="msg"`, gone)
	cancelled.lacks(t, `<form id="msg"`)
	failed := a.do(get("Mia", "/tasks/3"))
	failed.has(t, http.StatusOK)
	failed.lacks(t, `id="msg"`, gone, "Message claude")
	for _, id := range []domain.TaskID{"2", "3"} {
		refused := a.do(messageFrom("Mia", id, "go on"))
		refused.has(t, http.StatusConflict, `id="notes"`)
		if refused.header.Get("HX-Reswap") != "none" {
			t.Errorf("task %s: the refusal would replace the message box", id)
		}
	}
}

func TestAReadOnlyPersonSeesWhyTheyCannotMessageOrReRun(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	b := r.as(ben)
	for _, path := range []string{"/tasks/21", "/tasks/23"} {
		page := b.call(get("", path))
		page.has(t, http.StatusOK, `<div id="msg"`, readBen)
		page.lacks(t, `<form id="msg"`, ">Re-run</button>")
	}
	a := r.as(ana)
	a.call(get("", "/tasks/21/activity")).has(t, http.StatusOK, `<form id="msg"`)
	if got := strings.Count(a.call(get("", "/tasks/21")).body, readBen); got != 0 {
		t.Errorf("a person who can push is told they cannot: %d", got)
	}
	b.call(req{method: http.MethodPost, path: "/api/tasks/21/input", form: url.Values{"text": {"go"}}, headers: map[string]string{"HX-Request": "true"}}).has(t, http.StatusForbidden, readBen)
}

func TestSendOnATaskWithNoLiveLinkAnswersWithAToast(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.seedEnded("4", domain.Failed, 10*time.Minute)
	running := seeded("5", 0, domain.Running, "Mia")
	running.Runner = "gone-1"
	a.seed(running)
	failed := a.do(messageFrom("Mia", "4", "go on"))
	failed.has(t, http.StatusConflict, `id="notes"`, "The task has no live session.", "Re-run to continue.")
	live := a.do(messageFrom("Mia", "5", "go on"))
	live.has(t, http.StatusConflict, `id="notes"`, "The runner is reconnecting to the portal.")
	live.lacks(t, "Re-run")
	for _, r := range []reply{failed, live} {
		if r.header.Get("HX-Reswap") != "none" {
			t.Errorf("the refusal would replace the message box: %v", r.header)
		}
	}
}
