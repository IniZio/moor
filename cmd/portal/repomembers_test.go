package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	freshPath = "/api/repositories/github.com/example-org/fresh"
	freshRow  = `id="repo-github-com-example-org-fresh"`
)

var (
	// pia pushes to shop-web and fresh, and to uninstalled, which the App is not on.
	pia = githubtest.User{ID: 3010, Login: "pia", Name: "Pia Example", Repositories: []string{"example-org/shop-web", "example-org/fresh", "example-org/uninstalled"}}
	// rae reads fresh and pushes to shop-web.
	rae   = githubtest.User{ID: 3011, Login: "rae", Name: "Rae Example", Repositories: []string{"example-org/shop-web"}, ReadOnly: []string{"example-org/fresh"}}
	fresh = domain.Repo{Host: "github.com", Path: "example-org/fresh"}
)

type addable struct {
	Repositories []struct{ Repository string } `json:"repositories"`
	App          string                        `json:"app"`
	InstallURL   string                        `json:"install_url"`
}

func (b *browser) addable() addable {
	b.t.Helper()
	w := b.call(req{method: http.MethodGet, path: "/api/repositories/addable"})
	var out addable
	if w.code != http.StatusOK || json.Unmarshal([]byte(w.body), &out) != nil {
		b.t.Fatalf("addable: %d %s", w.code, w.body)
	}
	return out
}

func names(a addable) string {
	var out []string
	for _, r := range a.Repositories {
		out = append(out, r.Repository)
	}
	return strings.Join(out, " ")
}

func TestOnlyARepositoryTheAppReachesAndThePersonPushesToCanBeAddedAndItJoinsTheList(t *testing.T) {
	t.Parallel()
	r := reachApp(t, "example-org/fresh")
	r.gh.SetApp("oursky-moor", "Oursky Moor")
	p, reader := r.as(pia), r.as(rae)

	if got := names(p.addable()); got != "github.com/example-org/fresh" {
		t.Errorf("pia may add %q, want only fresh: shop-web has tasks and uninstalled is not on the App", got)
	}
	if got := reader.addable(); len(got.Repositories) != 0 {
		t.Errorf("rae reads fresh and may add nothing: %v", got)
	}
	if a := p.addable(); a.App != "oursky-moor" || a.InstallURL != "https://github.com/apps/oursky-moor/installations/new" {
		t.Errorf("the install link: %+v", a)
	}
	asked := 0
	for _, c := range r.gh.Calls() {
		if c.Method == http.MethodGet && c.Path == "/app" {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("the App's name was asked %d times, want once and kept", asked)
	}
	p.call(req{method: http.MethodGet, path: "/repositories"}).lacks(t, freshRow)

	reader.call(req{method: http.MethodPost, path: freshPath}).has(t, http.StatusForbidden, "You can read example-org/fresh but not push to it")
	p.call(req{method: http.MethodPost, path: "/api/repositories/github.com/example-org/uninstalled"}).has(t, http.StatusConflict, "uninstalled")
	p.call(req{method: http.MethodPost, path: "/api/repositories/github.com/example-org/nowhere"}).has(t, http.StatusNotFound)
	tok := p.mint("nightly")
	r.do(asService(http.MethodPost, freshPath, tok, "")).has(t, http.StatusForbidden, "Only a person can do this, not a service token.")
	p.call(req{method: http.MethodGet, path: "/repositories"}).lacks(t, freshRow)

	p.call(req{method: http.MethodPost, path: freshPath}).has(t, http.StatusOK, `"added":true`)
	p.call(req{method: http.MethodGet, path: "/repositories"}).has(t, http.StatusOK, freshRow)
	p.call(req{method: http.MethodPost, path: freshPath}).has(t, http.StatusOK, `"added":false`)
	if got := names(p.addable()); got != "" {
		t.Errorf("fresh is added and still offered: %q", got)
	}
	cur := p.call(req{method: http.MethodGet, path: freshPath + "/spec"})
	cur.has(t, http.StatusOK, `"version":1`)
}

func TestRemovingARepositoryDropsItsSettingsAndKeepsItsTasksAndIsRefusedWhileOneIsLive(t *testing.T) {
	t.Parallel()
	r := reachApp(t, "example-org/fresh")
	p := r.as(pia)
	p.call(req{method: http.MethodPost, path: freshPath}).has(t, http.StatusOK)
	r.seed(on(seeded("31", 5, domain.Running, "Kim"), fresh))

	p.call(req{method: http.MethodDelete, path: freshPath}).has(t, http.StatusConflict, "example-org/fresh has 1 task live")
	p.call(req{method: http.MethodGet, path: "/repositories"}).has(t, http.StatusOK, freshRow)
	r.as(rae).call(req{method: http.MethodDelete, path: freshPath}).has(t, http.StatusForbidden, "You can read example-org/fresh but not push to it")
	r.do(asService(http.MethodDelete, freshPath, p.mint("nightly"), "")).has(t, http.StatusForbidden, "Only a person can do this")

	r.seed(on(seeded("32", 6, domain.Done, "Kim"), docs))
	r.seed(on(seeded("33", 7, domain.Failed, "Kim"), domain.Repo{Host: "github.com", Path: "example-org/shop-web"}))
	got := p.call(req{method: http.MethodGet, path: "/api/repositories/github.com/example-org/shop-web"})
	got.has(t, http.StatusOK, `"tasks":3`, `"live_tasks":1`)
}

func TestARepositoryWithNoLiveTaskIsRemovedAndANoSettingsOneIsRefusedWithAReason(t *testing.T) {
	t.Parallel()
	r := reachApp(t, "example-org/fresh")
	p := r.as(pia)
	p.call(req{method: http.MethodPost, path: freshPath}).has(t, http.StatusOK)
	r.seed(on(seeded("31", 5, domain.Done, "Kim"), fresh))
	p.call(req{method: http.MethodGet, path: freshPath}).has(t, http.StatusOK, `"tasks":1`, `"live_tasks":0`)

	p.call(req{method: http.MethodDelete, path: freshPath}).has(t, http.StatusOK, `"removed":true`, `"tasks":1`)
	p.call(req{method: http.MethodGet, path: freshPath + "/spec"}).has(t, http.StatusOK, `"version":0`)
	p.call(req{method: http.MethodDelete, path: freshPath}).has(t, http.StatusConflict, "has no settings of its own in moor to remove")
}
