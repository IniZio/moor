package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// pageSaid is the error a page's own route answered with.
func pageSaid(t *testing.T, got reply) string {
	t.Helper()
	var sent struct{ Error string }
	if got.code < 400 {
		t.Fatalf("%d %s, want an error", got.code, got.body)
	}
	if json.Unmarshal([]byte(got.body), &sent) != nil || sent.Error == "" {
		return strings.TrimSpace(got.body)
	}
	return sent.Error
}

// agentOf calls a tool as mia's agent on the Try rig.
func (r *tryRig) agentOf(token string) func(string, map[string]any) (string, bool) {
	return func(tool string, args map[string]any) (string, bool) {
		r.t.Helper()
		return toolText(r.t, r.app.do(personCall(token, tool, args)))
	}
}

// startSaved starts the Dependency check as mia's agent and gives the new task's number and the answer.
func (r *tryRig) startSaved(say func(string, map[string]any) (string, bool)) (string, string) {
	r.t.Helper()
	before := r.ids()
	started, _ := say("saved_task_start", map[string]any{"spec": "Dependency check", "input": "example-org/shop-web"})
	ids := newIDs(before, r.ids())
	if len(ids) != 1 {
		r.t.Fatalf("saved_task_start answered %q and started %v", started, ids)
	}
	return ids[0], started
}

func TestAPersonsAgentStartsASavedTaskAndReadsItAsThePageDoes(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	say := r.agentOf(mia.session())
	if list, isErr := say("saved_task_list", nil); isErr || !strings.Contains(list, "Dependency check\n") {
		t.Errorf("saved_task_list: error %v, %q", isErr, list)
	}
	id, started := r.startSaved(say)
	if !strings.HasPrefix(started, "task "+id+" is ") || !strings.HasSuffix(started, " on example-org/shop-web: https://portal.example.test/tasks/"+id+"\n") {
		t.Errorf("saved_task_start answered %q", started)
	}
	gone, isErr := say("saved_task_start", map[string]any{"spec": "No such", "input": "example-org/shop-web"})
	page := pageSaid(t, mia.call(req{method: http.MethodPost, path: "/api/task-specs/No%20such/run", json: true, body: `{"input":"example-org/shop-web"}`}))
	if !isErr || gone != page+"\n" {
		t.Errorf("a saved task that is gone: error %v, %q, page %q", isErr, gone, page)
	}
	read, _ := say("task_read", map[string]any{"task": id})
	for _, want := range []string{"task " + id + " queued\nrepository: example-org/shop-web\nsaved task: Dependency check\nstarted: ", "page: https://portal.example.test/tasks/" + id + "\n"} {
		if !strings.Contains(read, want) {
			t.Errorf("task_read lacks %q: %q", want, read)
		}
	}
}

func TestAPersonsAgentWaitsForATaskItsOwnStopEnds(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	token := r.as(homeWriter).session()
	say := r.agentOf(token)
	id, _ := r.startSaved(say)
	waited := make(chan reply, 1)
	go func() { waited <- r.app.do(personCall(token, "task_wait", map[string]any{"task": id})) }()
	if stopped, isErr := say("task_stop", map[string]any{"task": id}); isErr || stopped != "Stopped. Task "+id+" is cancelled.\n" {
		t.Errorf("task_stop: error %v, %q", isErr, stopped)
	}
	select {
	case got := <-waited:
		if text, isErr := toolText(t, got); isErr || !strings.HasPrefix(text, "task "+id+" cancelled\n") {
			t.Errorf("task_wait: error %v, %q", isErr, text)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("task_wait did not wake when the task was stopped")
	}
}

func TestAPersonsAgentReadsATryAsThePageShowsIt(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "")
	say := r.agentOf(r.as(homeWriter).session())
	r.saveDependencyCheck(depMajors)
	if text, isErr := say("try_start", savedTry); isErr {
		t.Fatalf("try_start refused: %q", text)
	}
	tried, isErr := say("try_read", map[string]any{"try": 1})
	for _, want := range []string{"try 1 on Dependency check: spec v1 against v2\nruns per case and arm: 1\ndelta: ", "\tcand\ttask ", "\tbase\ttask ", "read the comparison: https://portal.example.test/tries/1\n"} {
		if isErr || !strings.Contains(tried, want) {
			t.Errorf("try_read lacks %q: error %v, %q", want, isErr, tried)
		}
	}
	if text, isErr := say("try_read", map[string]any{"try": 99}); !isErr || text != "try 99 not found\n" {
		t.Errorf("a Try that is none: error %v, %q", isErr, text)
	}
}

func TestAPersonsAgentFindsNoTaskOrRepositoryItsPersonDoesNotReach(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	r.add(shopWeb, docs)
	for _, tool := range []string{"task_read", "task_wait", "task_screen", "task_stop", "task_end"} {
		r.says(a.session(), tool, map[string]any{"task": "22"}, true, "task 22 not found\n")
	}
	for _, tool := range []string{"repository_read", "repository_prepare"} {
		r.says(a.session(), tool, map[string]any{"repository": "example-org/docs-site"}, true, "repository example-org/docs-site not found\n")
	}
}

func TestAPersonsAgentIsRefusedAsAReaderIsOnThePage(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	b := r.as(ben)
	r.add(shopWeb, docs)
	for _, tool := range []string{"task_stop", "task_end"} {
		r.says(b.session(), tool, map[string]any{"task": "21"}, true, readBen+"\n")
	}
	r.says(b.session(), "repository_prepare", map[string]any{"repository": "example-org/shop-web"}, true, readBen+"\n")
	if text, isErr := toolText(t, r.do(personCall(b.session(), "task_read", map[string]any{"task": "21"}))); isErr || !strings.HasPrefix(text, "task 21 running\nrepository: example-org/shop-web\n") {
		t.Errorf("a reader reads: error %v, %q", isErr, text)
	}
}

func TestAPersonsAgentReadsARepositoryAndIsToldWhatItsPageSays(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	r.add(shopWeb, docs)
	text, isErr := toolText(t, r.do(personCall(a.session(), "repository_read", map[string]any{"repository": "example-org/shop-web"})))
	if want := "repository github.com/example-org/shop-web: push\nsetup command: make setup\n"; isErr || !strings.HasPrefix(text, want) {
		t.Errorf("repository_read: error %v, %q, want it to start %q", isErr, text, want)
	}
	prepare := pageSaid(t, a.call(req{method: http.MethodPost, path: "/api/repositories/github.com/example-org/shop-web/build"}))
	r.says(a.session(), "repository_prepare", map[string]any{"repository": "example-org/shop-web"}, true, prepare+"\n")
	screen := pageSaid(t, a.call(get("", "/api/tasks/21/screen")))
	r.says(a.session(), "task_screen", map[string]any{"task": "21"}, true, screen+"\n")
}
