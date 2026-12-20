package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestARevokeEndsThePrepareTaskThatWaitsForTheMachineAndNoOther(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	m, other := enrol(t, p, "host-a"), enrol(t, p, "host-b")
	tasks, db := p.tasks()
	for id, on := range map[domain.TaskID]string{"p1": m.id, "p2": other.id} {
		mark := domain.Prepare{Machine: domain.RunnerID(on), Key: "k", Setup: "make setup"}
		if _, err := tasks.StartPrepare(t.Context(), domain.PrepareStart{ID: id, Repo: shopWeb, Commit: "c1", By: "Mia", Prompt: "p", Mark: mark}); err != nil {
			t.Fatal(err)
		}
	}
	p.do(req{method: http.MethodPost, path: "/api/machines/" + m.id + "/revoke", person: "Mia"}).has(t, http.StatusNoContent)
	for id, want := range map[domain.TaskID]domain.State{"p1": domain.Cancelled, "p2": domain.Queued} {
		if got, err := db.Load(t.Context(), id); err != nil || got.State != want {
			t.Errorf("%s is %s, %v, want %s", id, got.State, err, want)
		}
	}
}

func TestPrepareNowStartsATaskThePageLinksAndSaysWhyItsStateWasNotSaved(t *testing.T) {
	t.Parallel()
	r := newWarmRigWith(t, func(c *config) { c.prepareTasks = true }, nil, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	r.buildNow("Mia").has(t, http.StatusOK, "Preparing on host-a.")
	row := r.shopRow()
	if !strings.Contains(row, `>Preparing</span><span class="mo-st-box-line mo-st-why">: an agent runs the setup command`) || !strings.Contains(row, `href="/tasks/1"`) {
		t.Fatalf("the page does not show the Prepare task: %s", row)
	}
	r.buildNow("Ken").has(t, http.StatusOK, "Already preparing on host-a.")
	tasks, db := r.tasks()
	eventually(t, "the Prepare task running", func() bool {
		got, err := db.Load(t.Context(), "1")
		return err == nil && got.State == domain.Running && got.MaySave() && got.StartedBy == "Mia"
	})
	code, box := askBox(r.replica, "1")
	if code != http.StatusOK || !strings.Contains(box.SetupFailed, "runner is too old") {
		t.Fatalf("%d, %+v, want a runner with no warm.save to say so", code, box)
	}
	if row := r.shopRow(); !strings.Contains(row, `>Failed</span><span class="mo-st-box-line mo-st-why">: the state could not be saved`) || !strings.Contains(row, `href="/tasks/1"`) {
		t.Errorf("the page after it: %s", row)
	}
	if _, err := tasks.Cancel(t.Context(), "1"); err != nil {
		t.Fatal(err)
	}
	r.do(hx(req{method: http.MethodPost, path: "/api/tasks/1/retry", person: "Mia"})).has(t, http.StatusConflict, "Press Prepare now")
}

func TestAPreparedBoxMakesTheStateReady(t *testing.T) {
	t.Parallel()
	r := newWarmRigWith(t, func(c *config) { c.prepareTasks = true }, nil, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	r.m.host.mu.Lock()
	r.m.host.saves = true
	r.m.host.mu.Unlock()
	r.buildNow("Mia").has(t, http.StatusOK, "Preparing on host-a.")
	_, db := r.tasks()
	eventually(t, "the Prepare task running", func() bool {
		got, err := db.Load(t.Context(), "1")
		return err == nil && got.State == domain.Running
	})
	if code, box := askBox(r.replica, "1"); code != http.StatusOK || box.SetupFailed != "" || box.StateFailed != "" {
		t.Fatalf("%d, %+v", code, box)
	}
	rows, err := db.WarmStates(t.Context(), shopWeb, domain.RunnerID(r.m.id))
	if err != nil || len(rows) != 1 || rows[0].Phase != domain.WarmReady || rows[0].Image != "img" {
		t.Errorf("rows %+v, %v", rows, err)
	}
}
