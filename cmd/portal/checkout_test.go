package main

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestAPullRequestTaskChecksOutItsHeadCommitThroughThePullRequestRef(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/pr-evidence.yaml": evidenceSpec})
	got := r.load(r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0])
	if got.Ref != "refs/pull/90/head" || got.Commit != "5f0e2b19c4d7" {
		t.Fatalf("the task checks out %q at %q", got.Ref, got.Commit)
	}
}

func TestAFailedBackgroundCheckoutShowsItsReasonOnTheRunPageAndTheTaskKeepsRunning(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.host.failCheckout = "fatal: unable to access the repository: The requested URL returned error: 403"
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	id := p.startReading("Fix the checkout")
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	want := domain.NoteText(domain.PhaseCheckoutFailed, "shop-web: "+m.host.failCheckout)
	eventually(t, "the failed checkout's note", func() bool { return slices.Contains(notesOf(t, p, id, ""), want) })
	p.do(req{method: http.MethodGet, path: "/tasks/" + string(id) + "/activity", person: "Mia"}).has(t, http.StatusOK, "Failed: "+m.host.failCheckout)
	if got, _ := db.Load(context.Background(), id); got.State != domain.Running {
		t.Fatalf("after the failed checkout the task is %s, want running", got.State)
	}
}
