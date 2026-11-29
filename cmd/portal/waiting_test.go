package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// waitingFor reads what the task's JSON says it waits for.
func waitingFor(t *testing.T, p *replica, id domain.TaskID) (reason, text string, tasks []string) {
	t.Helper()
	res := p.do(get("Mia", "/api/tasks/"+string(id)))
	res.has(t, http.StatusOK)
	var out struct {
		Task struct {
			WaitingFor *struct {
				Reason string   `json:"reason"`
				Text   string   `json:"text"`
				Tasks  []string `json:"tasks"`
			} `json:"waiting_for"`
		} `json:"task"`
	}
	if err := json.Unmarshal([]byte(res.body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Task.WaitingFor == nil {
		return "", "", nil
	}
	w := out.Task.WaitingFor
	return w.Reason, w.Text, w.Tasks
}

func TestAWaitingTaskSaysWhatItWaitsFor(t *testing.T) {
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")

	first := p.startTask("Fix the checkout")
	if reason, text, _ := waitingFor(t, p, first); reason != "no_machine" || text != "Waiting for a machine. No machine is linked." {
		t.Errorf("no machine linked: %q, %q", reason, text)
	}
	p.do(get("Mia", "/tasks/"+string(first))).has(t, http.StatusOK, "Waiting for a machine. No machine is linked.")

	m.run(t, p.addr)
	eventually(t, "the first task running", stateIs(t, db, first, domain.Running))
	if reason, _, _ := waitingFor(t, p, first); reason != "" {
		t.Errorf("a running task waits for %q", reason)
	}
	second := p.startTask("Add a coupon field")
	reason, text, tasks := waitingFor(t, p, second)
	if reason != "slots_taken" || len(tasks) != 1 || tasks[0] != string(first) || !strings.HasSuffix(text, "taken by #"+string(first)+".") {
		t.Errorf("slot taken: %q, %q, %v", reason, text, tasks)
	}
	p.do(get("Mia", "/tasks/"+string(second))).has(t, http.StatusOK, `<a class="lnk" href="/tasks/`+string(first)+`">#`+string(first)+"</a>.")

	p.act("Mia", m.id, "drain").has(t, http.StatusOK)
	eventually(t, "the second task waits for a draining machine", func() bool {
		reason, _, _ := waitingFor(t, p, second)
		return reason == "draining"
	})
}
