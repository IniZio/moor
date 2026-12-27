package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// bigSpec is a saved task whose tasks hold two Boxes at once.
func bigSpec(name string) string {
	return "name: " + name + "\non:\n  workflow_dispatch: {}\nboxes: 2\nprompt: Do the big thing.\n"
}

// runBig starts a run of the saved task name by hand and gives its id.
func (p *replica) runBig(name string) domain.TaskID {
	p.t.Helper()
	res := p.do(req{method: http.MethodPost, path: "/api/task-specs/" + name + "/run", person: "Ken", json: true, body: `{"input":"example-org/shop-web"}`})
	res.has(p.t, http.StatusOK)
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(res.body), &out); err != nil {
		p.t.Fatal(err)
	}
	return domain.TaskID(out.Task.ID)
}

func TestAQueuedTaskBehindOneThatHoldsMoreSlotsSaysItWaitsBehindIt(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	for _, name := range []string{"big-a", "big-b"} {
		if _, err := p.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/" + name + ".yaml", Text: bigSpec(name), By: "Ken"}); err != nil {
			t.Fatal(err)
		}
	}
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.slots = 3
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })

	running := p.runBig("big-a")
	eventually(t, "the task of 2 Boxes running", stateIs(t, db, running, domain.Running))
	e := p.runBig("big-b")
	later := p.startTask("Fix the checkout")
	eventually(t, "the later task behind the earlier", func() bool {
		reason, _, _ := waitingFor(t, p, later)
		return reason == "behind_queued"
	})
	reason, text, tasks := waitingFor(t, p, later)
	if want := "Queued behind #" + string(e) + ". It is ahead in the queue and waits for 2 free slots."; reason != "behind_queued" || text != want || len(tasks) != 1 || tasks[0] != string(e) {
		t.Errorf("the later task says %q, %q, %v; want behind_queued, %q and #%s", reason, text, tasks, want, e)
	}
	p.do(get("Mia", "/tasks/"+string(later))).has(t, http.StatusOK, "Queued behind <a", `href="/tasks/`+string(e)+`">#`+string(e)+"</a>.", "It is ahead in the queue and waits for 2 free slots.")
	if row := rowFor(t, p.do(get("Mia", "/tasks")).body, later); !strings.Contains(row, `<span data-wait`) || !strings.Contains(row, "Queued behind #"+string(e)+"</span>") {
		t.Errorf("the later task's row does not say it waits behind #%s: %s", e, row)
	}
	if reason, text, _ := waitingFor(t, p, e); reason != "slots_taken" || !strings.HasPrefix(text, "Queued for 2 free slots.") {
		t.Errorf("the earlier task says %q, %q; want slots taken, queued for 2 free slots", reason, text)
	}
	p.do(get("Mia", "/tasks/"+string(e))).has(t, http.StatusOK, "Queued for 2 free slots")
}
