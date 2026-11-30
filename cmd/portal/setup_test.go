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
	"github.com/IniZio/moor/internal/wire"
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

// askBox asks for the task's Box as its desk's first shell command does, and gives the status and the answer.
func askBox(p *replica, id domain.TaskID) (int, wire.BoxAnswer) {
	r := p.do(req{method: http.MethodPost, path: "/internal/tasks/" + string(id) + "/box", headers: map[string]string{"Authorization": "Bearer " + p.taskToken(string(id))}})
	var got wire.BoxAnswer
	_ = json.Unmarshal([]byte(r.body), &got)
	return r.code, got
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
	if got := m.host.askedSetups(); len(got) != 0 {
		t.Fatalf("setups %+v before the first command, want none", got)
	}
	if code, got := askBox(p, id); code != http.StatusOK || got.Box != wire.BoxStarted {
		t.Fatalf("the first command got %d %+v", code, got)
	}
	if got := m.host.askedSetups(); len(got) != 1 || got[0] != (runner.Setup{Task: string(id), Line: "make setup"}) {
		t.Fatalf("setups %+v, want the shop's line once", got)
	}
	eventually(t, "the setup note", func() bool {
		return strings.Join(setupNotes(t, p, id), "|") == domain.NoteText(domain.PhaseSetup, "make setup\ninstalled 41 packages")
	})
	p.do(get("Mia", "/tasks/"+string(id)+"/agent")).has(t, http.StatusOK, "Run the setup line", "make setup", "installed 41 packages")
}

func TestASetupLineUnderWayShowsAsTheRunningStepWithItsTailOnThePageAndInTheSnapshot(t *testing.T) {
	gate := make(chan struct{})
	p, _ := setupRig(t, map[string]string{shopSetupFile: "make setup\n"}, func(m *machineRig) {
		m.host.setupTail, m.host.setupGate = "installing 12 of 41", gate
	})
	_, db := p.tasks()
	id := p.startTask("Fix the checkout")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	answered := make(chan wire.BoxAnswer, 1)
	go func() { _, got := askBox(p, id); answered <- got }()
	live := domain.NoteText(domain.PhaseSetupRunning, "make setup\ninstalling 12 of 41")
	eventually(t, "the tail as a note while the line runs", func() bool { return slices.Contains(notesOf(t, p, id, domain.PhaseSetupRunning), live) })
	if got, _ := db.Load(context.Background(), id); got.State != domain.Running {
		t.Fatalf("the task is %s while its setup line runs, want running", got.State)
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
	p.do(get("Mia", "/tasks/"+string(id)+"/agent")).has(t, http.StatusOK, "Run the setup line", "make setup", "installing 12 of 41")

	close(gate)
	if got := <-answered; got.Box != wire.BoxStarted {
		t.Fatalf("the first command got %+v", got)
	}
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

func TestAFailedSetupFailsTheFirstCommandWithTheOutputTailAndRunsOnceOnly(t *testing.T) {
	p, m := setupRig(t, map[string]string{shopSetupFile: "make setup"}, func(m *machineRig) { m.host.failSetup = "make: *** [setup] Error 1" })
	_, db := p.tasks()
	id := p.startTask("Fix the checkout")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	want := "set up github.com/example-org/shop-web with make setup: " + m.host.failSetup
	if code, got := askBox(p, id); code != http.StatusOK || got.SetupFailed != want {
		t.Fatalf("the first command got %d %+v, want the failure %q", code, got, want)
	}
	if code, got := askBox(p, id); code != http.StatusOK || got.SetupFailed != "" {
		t.Fatalf("a later command got %d %+v, want the failure told once", code, got)
	}
	if got, _ := db.Load(context.Background(), id); got.State != domain.Running {
		t.Fatalf("after the failed setup the task is %s, want running", got.State)
	}
	if got := m.host.askedSetups(); len(got) != 1 {
		t.Fatalf("setups %+v, want the one that failed and no retry", got)
	}
	eventually(t, "the failed setup step under Agent", func() bool {
		return strings.Contains(p.do(get("Mia", "/tasks/"+string(id)+"/agent")).body, "make: *** [setup] Error 1")
	})
}
