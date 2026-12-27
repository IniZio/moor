package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// Both arms of a Try run on linked runners and each calls forge_clone: the run repository answers the commit its own
// start record holds with no checkout of its own, a repository the spec does not grant gets the four lines, and the
// forge is written nothing.
func TestAForgeCloneInATryReadsEachArmsRecordedTreeAndWritesNothingToTheForge(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	r := newTryRigWith(t, "", func(c *config) { c.publicURL = "http://" + addr })
	r.gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: fakeHead})
	if _, err = r.git.Commit("clone-try", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec}); err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: r.portal.handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	p := &replica{app: r.app, addr: addr}
	mia := r.as(homeWriter)
	hosts := []*machineRig{enrolBy(t, mia, p, "host-a"), enrolBy(t, mia, p, "host-b")}
	for _, m := range hosts {
		m.run(t, p.addr)
	}
	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"clone-try"}`}).has(t, http.StatusCreated)
	ids := r.ids()
	_, db := r.app.tasks()
	for _, id := range ids {
		cloneOnArm(t, p, db, id)
	}
	for _, m := range hosts {
		if got := m.host.checkouts(); got != "shop-web" {
			t.Errorf("%s checked out %q, want its arm's launch alone", m.id, got)
		}
	}
	if opened, comments := r.gh.Opened(), r.gh.Comments(); len(opened)+len(comments) != 0 {
		t.Errorf("the forge was written %+v and %+v", opened, comments)
	}
}

// enrolBy adds a machine as the person signed in to b and joins it with a fresh key under name.
func enrolBy(t *testing.T, b *browser, p *replica, name string) *machineRig {
	t.Helper()
	added := b.call(req{method: http.MethodPost, path: "/api/machines"})
	added.has(t, http.StatusCreated)
	var out struct {
		JoinCommand string `json:"join_command"`
	}
	if err := json.Unmarshal([]byte(added.body), &out); err != nil {
		t.Fatal(err)
	}
	m := joinCommand.FindStringSubmatch(out.JoinCommand)
	if m == nil {
		t.Fatalf("join command %q", out.JoinCommand)
	}
	body, key := joinBody(t, m[2], m[3], name)
	p.do(joinReq(body)).has(t, http.StatusOK)
	return &machineRig{id: m[2], key: key, host: newFakeHost(), sessions: &fakeSessions{}}
}

// cloneOnArm has the running arm id call forge_clone on its run repository, which answers the commit its start record
// holds, and on one its spec does not grant, which gets the four lines.
func cloneOnArm(t *testing.T, p *replica, db *store.Store, id string) {
	t.Helper()
	eventually(t, "arm "+id+" running", stateIs(t, db, domain.TaskID(id), domain.Running))
	tk, err := db.Load(context.Background(), domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	token := p.taskToken(id)
	text, isErr := callBoxTool(t, p.addr, id, token, "forge_clone", map[string]any{"repo": "."})
	want := "github.com/example-org/shop-web is checked out at /workspace/shop-web at commit " + string(tk.Lock.CommitOf(shopWeb))[:12] + "; read its AGENTS.md there if it has one.\n"
	if !tk.Measured() || isErr || text != want {
		t.Errorf("arm %s (measured %v): forge_clone of . answered %q (error %v), want %q", id, tk.Measured(), text, isErr, want)
	}
	other := domain.Repo{Host: "github.com", Path: "example-org/other"}
	lines := domain.ForgeRefusal(other, tk.SpecRef(), "forge_clone", other.String(), tk.ReadListReaches(other))
	if text, isErr := callBoxTool(t, p.addr, id, token, "forge_clone", map[string]any{"repo": other.String()}); !isErr || text != lines {
		t.Errorf("arm %s: forge_clone of a repository it may not read answered %q (error %v), want %q", id, text, isErr, lines)
	}
}

// checkouts is the directories the host checked out, in order.
func (h *fakeHost) checkouts() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.checkedOut, " ")
}
