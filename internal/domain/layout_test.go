package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnOldRecordKeepsTheTreeAtWorkspaceAndANewOneGivesEachGrantedRepositoryItsOwn(t *testing.T) {
	web := Repo{Host: "github.com", Path: "example-org/shop-web"}
	book := Repo{Host: "github.com", Path: "oursky/handbook"}
	free := Repo{Host: "github.com", Path: "example-org/secret-lib"}
	task := func(l *Lock, started Repo) Task {
		return Task{Repo: started, Lock: l, Repos: []TaskRepo{{Repo: started}, {Repo: web, Actions: []ForgeAction{ForgeRead}}, {Repo: book, Actions: []ForgeAction{ForgeRead}}}}
	}
	cases := []struct {
		name  string
		t     Task
		trees []string
		box   string
	}{
		{"no record yet", task(nil, web), nil, "/workspace"},
		{"a record before prefetch", task(&Lock{}, web), nil, "/workspace"},
		{"a per-repository record", task(&Lock{Layout: LayoutPerRepo}, web), []string{"/workspace/shop-web", "/workspace/handbook"}, "/workspace/shop-web"},
		{"a per-repository record whose run repository has no grant", task(&Lock{Layout: LayoutPerRepo}, free), []string{"/workspace/shop-web", "/workspace/handbook"}, "/workspace"},
	}
	for _, c := range cases {
		var trees []string
		for _, r := range c.t.Prefetched() {
			trees = append(trees, Tree(c.t.Layout().Dir(r)))
		}
		if len(trees) != len(c.trees) || (len(trees) > 0 && (trees[0] != c.trees[0] || trees[1] != c.trees[1])) {
			t.Errorf("%s: prefetched trees %v, want %v", c.name, trees, c.trees)
		}
		if got := Tree(c.t.BoxDir()); got != c.box {
			t.Errorf("%s: Box commands start in %s, want %s", c.name, got, c.box)
		}
	}
}

func TestARecordWithNoLayoutReadsAsTheOldOne(t *testing.T) {
	var l Lock
	if err := json.Unmarshal([]byte(`{"repos":[{"repo":"github.com/a/b"}],"images":{}}`), &l); err != nil || l.Layout != LayoutRoot {
		t.Fatalf("an old record reads as layout %q, %v", l.Layout, err)
	}
	b, err := json.Marshal(Lock{Layout: LayoutPerRepo})
	if err != nil || !strings.Contains(string(b), `"layout":"per-repo"`) {
		t.Fatalf("a new record writes %s, %v", b, err)
	}
}
