package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// threadFetchRig is a portal on a fetched home, with the App installed on the home and shop-web, and one linked machine.
func threadFetchRig(t *testing.T) (*replica, *machineRig) {
	t.Helper()
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, homePath, string(shopWeb.Path))
	fake.SetTree(string(shopWeb.Path), githubtest.Tree{Commit: shopDefault})
	fake.SetTree(homePath, githubtest.Tree{Commit: shopDefault})
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	atHome, fetch := gitHome(t)
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", atHome)
	p.setApp(key)
	p.do(put("Mia", 0, appDoc(fake.URL())+readGit)).has(t, http.StatusOK)
	fetch(p)
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	return p, m
}

// A thread among shop-web starts its agent with nothing checked out, and forge_clone then brings shop-web in.
func TestAThreadStartsWithNoCheckoutAndForgeCloneBringsAChannelRepositoryIn(t *testing.T) {
	t.Parallel()
	p, m := threadFetchRig(t)
	_, db := p.tasks()
	id := threadOn(t, p.app, shopWeb)
	eventually(t, "the thread running", stateIs(t, db, id, domain.Running))
	if got := m.host.checkouts(); got != "" {
		t.Errorf("checked out %q before the agent asked, want nothing", got)
	}
	want := "github.com/example-org/shop-web is checked out at /workspace/shop-web at commit " + fakeHead[:12] + "; read its AGENTS.md there if it has one.\n"
	if text, isErr := p.cloneTool(id, map[string]any{"repo": "example-org/shop-web"}); isErr || text != want {
		t.Errorf("forge_clone shop-web: error %v, %q, want %q", isErr, text, want)
	}
	if got := m.host.checkouts(); got != "shop-web" {
		t.Errorf("checked out %q, want shop-web alone, once", got)
	}
	if tk, err := db.Load(context.Background(), id); err != nil || !tk.Lock.TreeOf(shopWeb) {
		t.Errorf("the lock does not record the clone of shop-web: %v", err)
	}
}
