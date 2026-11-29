package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

const shopSetupFile = "repos/github.com/example-org/shop-web/setup"

// setupRig is a portal whose home folder holds the files, with a machine linked that has the host's fake.
func setupRig(t *testing.T, files map[string]string, mod func(*machineRig)) (*replica, *machineRig) {
	t.Helper()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withHome(writeHome(t, files)))
	p.withRepos()
	m := enrol(t, p, "host-a")
	if mod != nil {
		mod(m)
	}
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	return p, m
}

func setupNotes(t *testing.T, p *replica, id domain.TaskID) []string {
	t.Helper()
	_, db := p.tasks()
	rows, err := db.EventsAfter(context.Background(), id, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil && strings.HasPrefix(n.Text, domain.PhaseSetup) {
			out = append(out, n.Text)
		}
	}
	return out
}

func TestATaskOnARepositoryWithASetupFileRunsItsLineInTheBoxAndTheRunPageShowsTheOutput(t *testing.T) {
	p, m := setupRig(t, map[string]string{shopSetupFile: "make setup\n"}, nil)
	_, db := p.tasks()
	id := p.startTask("Fix the checkout")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	if got := m.host.askedSetups(); len(got) != 1 || got[0] != (runner.Setup{Task: string(id), Line: "make setup"}) {
		t.Fatalf("setups %+v, want the shop's line once", got)
	}
	eventually(t, "the setup note", func() bool {
		return strings.Join(setupNotes(t, p, id), "|") == domain.NoteText(domain.PhaseSetup, "make setup\ninstalled 41 packages")
	})
	p.do(get("Mia", "/tasks/"+string(id)+"/setup")).has(t, http.StatusOK, "Run the setup line", "make setup", "installed 41 packages")
}

func TestARepositoryWithNoSetupFileRunsNoSetupEvenWhenAnotherHasOne(t *testing.T) {
	p, m := setupRig(t, map[string]string{"repos/github.com/example-org/api/setup": "make api\n"}, nil)
	_, db := p.tasks()
	id := p.startTask("Fix the checkout")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	if got := m.host.askedSetups(); len(got) != 0 {
		t.Fatalf("setups %+v, want none", got)
	}
	if notes := setupNotes(t, p, id); len(notes) != 0 {
		t.Fatalf("setup notes %v", notes)
	}
}

func TestAFailedSetupFailsTheTaskWithTheOutputTailAndRunsOnceOnly(t *testing.T) {
	p, m := setupRig(t, map[string]string{shopSetupFile: "make setup"}, func(m *machineRig) { m.host.failSetup = "make: *** [setup] Error 1" })
	_, db := p.tasks()
	id := p.startTask("Fix the checkout")
	eventually(t, "the task failed", stateIs(t, db, id, domain.Failed))
	want := "set up github.com/example-org/shop-web with make setup: " + m.host.failSetup
	if got, _ := db.Load(context.Background(), id); got.Failure != want {
		t.Fatalf("failure %q, want %q", got.Failure, want)
	}
	if got := m.host.askedSetups(); len(got) != 1 {
		t.Fatalf("setups %+v, want the one that failed and no retry", got)
	}
	p.do(get("Mia", "/tasks/"+string(id))).has(t, http.StatusOK, "make: *** [setup] Error 1")
}
