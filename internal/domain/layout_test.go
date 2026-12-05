package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnOldRecordKeepsTheTreeAtWorkspaceAndANewOneGivesEachRepositoryWithATreeItsOwn(t *testing.T) {
	web := Repo{Host: "github.com", Path: "example-org/shop-web"}
	book := Repo{Host: "github.com", Path: "oursky/handbook"}
	free := Repo{Host: "github.com", Path: "example-org/secret-lib"}
	task := func(l *Lock, started Repo) Task { return readingTask(l, started, web, book) }
	cases := []struct {
		name  string
		t     Task
		trees []string
		box   string
	}{
		{"no record yet", task(nil, web), nil, "/workspace"},
		{"a record before prefetch", task(&Lock{}, web), nil, "/workspace"},
		{"a per-repository record", task(perRepo(web, book), web), []string{"/workspace/shop-web", "/workspace/handbook"}, "/workspace/shop-web"},
		{"a per-repository record whose run repository has no tree", task(perRepo(web, book), free), []string{"/workspace/shop-web", "/workspace/handbook"}, "/workspace"},
		{"a per-repository record with no tree", task(&Lock{Layout: LayoutPerRepo}, web), nil, "/workspace"},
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

// readingTask is a task started on started, granted a read of each other repository of reads.
func readingTask(l *Lock, started Repo, reads ...Repo) Task {
	repos := []TaskRepo{{Repo: started}}
	for _, r := range reads {
		if r != started {
			repos = append(repos, TaskRepo{Repo: r, Actions: []ForgeAction{ForgeRead}})
		}
	}
	return Task{Repo: started, Lock: l, Repos: repos}
}

func perRepo(trees ...Repo) *Lock {
	l := &Lock{Layout: LayoutPerRepo}
	for _, r := range trees {
		l.Repos = append(l.Repos, LockRepo{Repo: r.String(), Tree: true})
	}
	return l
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
