package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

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
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")

	first := p.startTask("Fix the checkout")
	if reason, text, _ := waitingFor(t, p, first); reason != "no_machine" || text != "Queued for a machine. No machine is linked." {
		t.Errorf("no machine linked: %q, %q", reason, text)
	}
	p.do(get("Mia", "/tasks/"+string(first))).has(t, http.StatusOK, `id="wait-head">No machine is linked.</span>`,
		`Link one in <a class="`, `href="/machines">Machines</a>.`, "Queued for a machine · ")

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
	p.do(get("Mia", "/tasks/"+string(second))).has(t, http.StatusOK, `href="/tasks/`+string(first)+`">#`+string(first)+"</a>.")

	p.act("Mia", m.id, "drain").has(t, http.StatusOK)
	eventually(t, "the second task waits for a draining machine", func() bool {
		reason, _, _ := waitingFor(t, p, second)
		return reason == "draining"
	})
}

func TestAQueuedTaskSaysItsMachineIsReconnectingWhileTheLinkIsGone(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	if _, err := db.Linked(context.Background(), domain.RunnerID(m.id), "test", "", time.Now().Add(-30*time.Second)); err != nil {
		t.Fatal(err)
	}

	id := p.startTask("Fix the checkout")
	if reason, text, _ := waitingFor(t, p, id); reason != "reconnecting" || text != "Queued for a machine. host-a is reconnecting." {
		t.Errorf("the machine was heard 30 s ago: %q, %q", reason, text)
	}
	page := p.do(get("Mia", "/tasks/"+string(id)))
	page.has(t, http.StatusOK, `id="wait-head">host-a is reconnecting.</span>`, "Queued for a machine · ")
	page.lacks(t, "Link one in")
	if row := rowFor(t, p.do(get("Mia", "/tasks")).body, id); !strings.Contains(row, `<span data-wait`) || !strings.Contains(row, `>Queued for a machine</span>`) {
		t.Errorf("the row does not say it waits for a machine: %s", row)
	}
}

// rowFor cuts the task's row out of the task list.
func rowFor(t *testing.T, body string, id domain.TaskID) string {
	t.Helper()
	row := between(t, body, `<tr id="row-`+string(id)+`" data-row`, "</tr>")
	return row
}

func TestAQueuedRowSaysItWaitsForAFreeSlot(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	first := p.startTask("Fix the checkout")
	eventually(t, "the first task running", stateIs(t, db, first, domain.Running))
	second := p.startTask("Add a coupon field")

	list := p.do(get("Mia", "/tasks"))
	list.has(t, http.StatusOK)
	if row := rowFor(t, list.body, second); !strings.Contains(row, `<span data-wait`) || !strings.Contains(row, `>Queued for a free slot</span>`) {
		t.Errorf("the queued row does not say what it waits for: %s", row)
	}
	if row := rowFor(t, list.body, first); strings.Contains(row, "data-wait") {
		t.Errorf("the running row says it waits: %s", row)
	}
	page := p.do(get("Mia", "/tasks/"+string(second)))
	page.has(t, http.StatusOK, `id="waits-for"`,
		`id="wait-head">Every machine&#39;s slots are taken by <a`, `href="/tasks/`+string(first)+`">#`+string(first)+"</a>.</span>", "Queued for a free slot · ")
	page.lacks(t, ">queued for a free slot</span>")
}

func TestATaskWaitsForMachinesToUpdateWhenEveryLinkedMachineIsUpdating(t *testing.T) {
	t.Parallel()
	p := updatingReplica(t)
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	_, end := m.runUpdating(t, p.addr)
	id := p.startTask("Translate the checkout copy")
	eventually(t, "the task waits for the update", func() bool {
		reason, _, _ := waitingFor(t, p, id)
		return reason == "updating"
	})
	_, text, _ := waitingFor(t, p, id)
	if !strings.HasPrefix(text, "Queued for a machine to finish updating.") || !strings.Contains(text, "host-a is updating to 1.0.0-nightly.9.") {
		t.Errorf("the wait line: %q", text)
	}
	task := p.do(get("Mia", "/tasks/"+string(id)))
	task.has(t, http.StatusOK, `id="wait-head">host-a is updating to 1.0.0-nightly.9.`, "Queued for a machine to finish updating · ")
	task.lacks(t, ">queued for machines to update</span>")
	if row := rowFor(t, p.do(get("Mia", "/tasks")).body, id); !strings.Contains(row, `<span data-wait`) || !strings.Contains(row, `>Queued for machines to update</span>`) {
		t.Errorf("the row does not say it waits for the update: %s", row)
	}

	end(errors.New("no space left on device"))
	eventually(t, "the task running once the runner kept its build", stateIs(t, db, id, domain.Running))
	if reason, _, _ := waitingFor(t, p, id); reason != "" {
		t.Errorf("a running task still waits for %q", reason)
	}
}
