package main

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAHeldBoxMadeForARepositoryReadsItWithNoTaskAndFollowsTheSettings(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.sql("UPDATE boxes SET repo_host = $2, repo_path = $3 WHERE key = $1", string(h.b.Key), string(shopWeb.Host), string(shopWeb.Path))
	p := h.policyOf(t, h.b.Key, h.box)
	if !reachesGitHub(p) || p.Repo.Path != string(shopWeb.Path) {
		t.Fatalf("the Box's policy reaches GitHub %v on %+v, want its repository %s", reachesGitHub(p), p.Repo, shopWeb.Path)
	}
	h.github(h.b.Key, h.box).has(t, http.StatusOK)
	if repos, perms := h.lastToken(t); len(repos) != 1 || repos[0] != "shop-web" || perms["contents"] != "read" || slices.ContainsFunc(slices.Collect(maps.Values(perms)), func(p string) bool { return p != "read" }) {
		t.Errorf("the token is for %v with %v, want shop-web with read alone", repos, perms)
	}
	cur := h.current()
	h.do(put("Mia", cur.Version, cur.Text+"\n# changed\n")).has(t, http.StatusOK)
	if next := h.policyOf(t, h.b.Key, h.box); next.Version <= p.Version || !reachesGitHub(next) {
		t.Errorf("after a settings change the policy is version %d, GitHub %v, want above %d with GitHub", next.Version, reachesGitHub(next), p.Version)
	}
}

func TestAHeldBoxMadeForNoRepositoryStillReachesNothingWithNoTask(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	if p := h.policyOf(t, h.b.Key, h.box); reachesGitHub(p) || len(p.Rules) != 0 {
		t.Errorf("a Box with no repository is served %+v, want no rule", p.Rules)
	}
	if got := h.github(h.b.Key, h.box); got.code == http.StatusOK {
		t.Errorf("a Box with no repository got a GitHub value: %s", got.body)
	}
}

func TestAHeldBoxMadeForNoRepositoryGetsTheGrantsOfItsLinesWithNoTask(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	cur := h.current()
	h.do(put("Mia", cur.Version, cur.Text+"  github-read:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n    allow: [\"GET /{allowed}.git/**\"]\n")).has(t, http.StatusOK)
	before := h.policyOf(t, h.b.Key, h.box)
	h.savedSpec(t, 0, boxShopRead)
	p := h.policyOf(t, h.b.Key, h.box)
	if !reachesGitHub(p) || p.Version < before.Version {
		t.Fatalf("the Box's policy reaches GitHub %v at version %d, want its lines' grant at or above %d", reachesGitHub(p), p.Version, before.Version)
	}
	named := h.do(asProxy(http.MethodPost, "/internal/credentials/value", h.box, `{"task":"`+string(h.b.Key)+`","credential":"github","repository":"example-org/shop-web"}`))
	named.has(t, http.StatusOK)
	if repos, perms := h.lastToken(t); len(repos) != 1 || repos[0] != "shop-web" || perms["contents"] != "read" || slices.ContainsFunc(slices.Collect(maps.Values(perms)), func(p string) bool { return p != "read" }) {
		t.Errorf("the token is for %v with %v, want shop-web with read alone", repos, perms)
	}
}

func TestAHeldBoxMadeForNoRepositoryGetsNoTokenForADotLine(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	w := domain.TaskSpecWrite{File: domain.BoxSpecFile(h.b.Key), Text: "permissions:\n  forge:\n    \".\": [read]\n", By: "kai", At: time.Now()}
	if _, err := h.store.SaveTaskSpec(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if p := h.policyOf(t, h.b.Key, h.box); reachesGitHub(p) {
		t.Errorf("a dot line on a Box with no repository reaches GitHub: %+v", p.Rules)
	}
	if got := h.do(asProxy(http.MethodPost, "/internal/credentials/value", h.box, `{"task":"`+string(h.b.Key)+`","credential":"github","repository":"example-org/shop-web"}`)); got.code == http.StatusOK {
		t.Errorf("a dot line got a GitHub value: %s", got.body)
	}
}
