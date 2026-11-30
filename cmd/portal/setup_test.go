package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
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
	return notesOf(t, p, id, domain.PhaseSetup)
}

func notesOf(t *testing.T, p *replica, id domain.TaskID, prefix string) []string {
	t.Helper()
	_, db := p.tasks()
	rows, err := db.EventsAfter(context.Background(), id, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil && strings.HasPrefix(n.Text, prefix) {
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

func TestASetupLineUnderWayShowsAsTheRunningStepWithItsTailOnThePageAndInTheSnapshot(t *testing.T) {
	gate := make(chan struct{})
	p, _ := setupRig(t, map[string]string{shopSetupFile: "make setup\n"}, func(m *machineRig) {
		m.host.setupTail, m.host.setupGate = "installing 12 of 41", gate
	})
	_, db := p.tasks()
	id := p.startTask("Fix the checkout")
	live := domain.NoteText(domain.PhaseSetupRunning, "make setup\ninstalling 12 of 41")
	eventually(t, "the tail as a note while the line runs", func() bool { return slices.Contains(notesOf(t, p, id, domain.PhaseSetupRunning), live) })
	if got, _ := db.Load(context.Background(), id); got.State != domain.Starting {
		t.Fatalf("the task is %s while its setup line runs, want starting", got.State)
	}
	var snap struct {
		Task struct {
			Setup *struct {
				State  string   `json:"state"`
				Line   string   `json:"line"`
				Output []string `json:"output"`
			} `json:"setup"`
		} `json:"task"`
	}
	read := func() {
		r := p.do(get("Mia", "/api/tasks/"+string(id)))
		r.has(t, http.StatusOK)
		snap.Task.Setup = nil
		if err := json.Unmarshal([]byte(r.body), &snap); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if s := snap.Task.Setup; s == nil || s.State != "running" || s.Line != "make setup" || strings.Join(s.Output, "/") != "installing 12 of 41" {
		t.Fatalf("the snapshot's setup is %+v, want running with the line and the tail", s)
	}
	p.do(get("Mia", "/tasks/"+string(id)+"/setup")).has(t, http.StatusOK, "Run the setup line", "make setup", "installing 12 of 41")

	close(gate)
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	// The start's answer and the note of the line having run come on different streams, so either can land first.
	eventually(t, "the setup note", func() bool { return len(setupNotes(t, p, id)) == 1 })
	read()
	if s := snap.Task.Setup; s == nil || s.State != "done" || strings.Join(s.Output, "/") != "installed 41 packages" {
		t.Fatalf("the snapshot's setup is %+v, want done with the tail it ended with", s)
	}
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
