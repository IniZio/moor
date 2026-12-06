package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

var shopLib = domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}

// readsLib is the dependency spec granted a read of shop-lib as well as its own repository.
var readsLib = strings.Replace(dependencySpec, "    \".\": [push, pull_request]\n", "    \".\": [push, pull_request]\n    \"example-org/shop-lib\": [read]\n", 1)

const (
	webAtCreation, webLater = "a1c0ffee0001a1c0ffee0001a1c0ffee0001a1c0", "b2c0ffee0002b2c0ffee0002b2c0ffee0002b2c0"
	libAtCreation, libLater = "c3c0ffee0003c3c0ffee0003c3c0ffee0003c3c0", "d4c0ffee0004d4c0ffee0004d4c0ffee0004d4c0"
)

// Both arms of a Try start on the commit each repository's default branch had when the Try was created, however far
// the branch moves before an arm starts, for the repository the task starts on and for one its spec grants a read of.
func TestATryStartsBothArmsOnTheDefaultBranchCommitsItWasCreatedWith(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	r := newTryRigWith(t, "", func(c *config) { c.publicURL = "http://" + addr })
	r.gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: webAtCreation})
	r.gh.SetTree("example-org/shop-lib", githubtest.Tree{Commit: libAtCreation})
	r.saveDependencyCheck(readsLib)
	if _, err = r.git.Commit("reads-lib", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill}); err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: r.portal.handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	p := &replica{app: r.app, addr: addr}
	mia := r.as(homeWriter)
	hosts := []*machineRig{enrolBy(t, mia, p, "host-a"), enrolBy(t, mia, p, "host-b")}

	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"reads-lib","base_ref":"reads-lib"}`}).has(t, http.StatusCreated)
	ids := r.ids()
	if len(ids) != 2 {
		t.Fatalf("tasks %v, want one per arm", ids)
	}
	_, db := r.app.tasks()
	hosts[0].run(t, p.addr)
	eventually(t, "the first arm running", func() bool { return countRunning(t, db, ids) == 1 })
	r.gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: webLater})
	r.gh.SetTree("example-org/shop-lib", githubtest.Tree{Commit: libLater})
	hosts[1].run(t, p.addr)
	eventually(t, "both arms running", func() bool { return countRunning(t, db, ids) == 2 })

	for _, id := range ids {
		tk, err := db.Load(context.Background(), domain.TaskID(id))
		if err != nil || tk.Lock == nil {
			t.Fatalf("arm %s: %v, lock %+v", id, err, tk.Lock)
		}
		if web, lib := tk.Lock.CommitOf(shopWeb), tk.Lock.CommitOf(shopLib); web != webAtCreation || lib != libAtCreation {
			t.Errorf("arm %s started on shop-web@%s and shop-lib@%s, want %s and %s from when the Try was created", id, web, lib, webAtCreation, libAtCreation)
		}
	}
}

func countRunning(t *testing.T, db *store.Store, ids []string) int {
	t.Helper()
	n := 0
	for _, id := range ids {
		tk, err := db.Load(context.Background(), domain.TaskID(id))
		if err != nil {
			t.Fatal(err)
		}
		if tk.State == domain.Running {
			n++
		}
	}
	return n
}

// A Try whose repository's default branch gives no commit is not created: no task starts, and the person is told which
// repository.
func TestATryIsNotCreatedWhenADefaultBranchGivesNoCommit(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	r.saveDependencyCheck(readsLib)
	if _, err := r.git.Commit("reads-lib", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill}); err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	refused := mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"reads-lib"}`})
	refused.has(t, http.StatusUnprocessableEntity, "The Try cannot start", "the default branch of github.com/example-org/shop-lib has no commit to start on")
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after a refused Try", ids)
	}
	mia.call(get("", "/tries/1")).has(t, http.StatusNotFound)
}
