package main

import (
	"maps"
	"net/http"
	"slices"
	"testing"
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
