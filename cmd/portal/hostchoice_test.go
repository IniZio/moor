package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestWorkThatNamesNoHostWaitsForTheDefaultOneAndRunsOnceItIsRemoved(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	p.withRepos()
	m, away := enrol(t, p, "host-a"), enrol(t, p, "host-b")
	_, db := p.tasks()
	m.slots = 2
	m.run(t, p.addr)
	eventually(t, "the room stored", hasRoom(t, db, m.id))
	p.do(req{method: http.MethodPut, path: "/api/hosts/default", person: "Mia", json: true, body: `{"host":"host-b"}`}).has(t, http.StatusNoContent)
	start := func(host string) domain.TaskID {
		t.Helper()
		got := p.do(req{method: http.MethodPost, path: "/api/tasks", person: "Mia", json: true, body: `{"repository":"example-org/shop-web","prompt":"go","host":"` + host + `"}`})
		got.has(t, http.StatusCreated)
		var out struct {
			Task struct{ ID domain.TaskID } `json:"task"`
		}
		if err := json.Unmarshal([]byte(got.body), &out); err != nil {
			t.Fatal(err)
		}
		return out.Task.ID
	}
	unnamed, named := start(""), start("host-a")
	on := func(id domain.TaskID, host string) func() bool {
		return func() bool {
			task, err := db.Load(t.Context(), id)
			return err == nil && string(task.Runner) == host
		}
	}
	eventually(t, "the task that names host-a runs there", on(named, m.id))
	if reason, text, _ := waitingFor(t, p, unnamed); reason != "other_machine" || text != "Queued for host-b, the default host. host-b is not linked." {
		t.Errorf("the unnamed task says %q, %q", reason, text)
	}
	p.do(req{method: http.MethodPost, path: "/api/hosts/" + away.id + "/revoke", person: "Mia"}).has(t, http.StatusNoContent)
	eventually(t, "the unnamed task runs on the host left", on(unnamed, m.id))
}
