package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

func (h *fakeHost) removedMirrors() [][]domain.Repo {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.mirrorsRemoved)
}

func TestAMachinesGitMirrorShowsOnTheRepositoryPageAndAnUnusedOneIsRemoved(t *testing.T) {
	t.Parallel()
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	docs := domain.Repo{Host: "github.com", Path: "example-org/docs"}
	now := time.Now().UTC().Truncate(time.Second)
	fake := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	fake.AddInstallation("example-org", false, "example-org/shop-web", "example-org/docs")
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withHome(writeHome(t, nil)),
		func(c *config) { c.gitCache = domain.DefaultGitCacheLimits() })
	p.setApp(key)
	p.do(put("Mia", 0, appDoc(fake.URL()))).has(t, http.StatusOK)
	saveSpecs(t, p, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	m := enrol(t, p, "host-a")
	m.host.mirrors = []runner.GitMirror{
		{Row: domain.MirrorRow{Repo: shop, Branch: "main", Tip: "8d1e04f3a9c2", SizeBytes: 84_000_000, Packs: 3, FilledAt: now.Add(-time.Hour), RefreshedAt: now.Add(-time.Hour), FirstFillSeconds: 802}},
		{Row: domain.MirrorRow{Repo: docs, Branch: "main", Tip: "aa11bb22cc33", SizeBytes: 5_000_000, FilledAt: now.Add(-40 * 24 * time.Hour), RefreshedAt: now.Add(-40 * 24 * time.Hour)}},
	}
	m.run(t, p.addr)
	eventually(t, "the unused docs mirror removed", func() bool {
		got := m.host.removedMirrors()
		return len(got) == 1 && slices.Equal(got[0], []domain.Repo{docs})
	})
	page := p.do(get("Mia", "/repositories/github.com/example-org/shop-web"))
	page.has(t, http.StatusOK, "Git cache: 84.0 MB, main at 8d1e04f, fetched 1 hour ago, last used 1 hour ago")
	list := p.do(get("Mia", "/repositories"))
	if row := repoRow(t, list.body, "repo-github-com-example-org-shop-web"); !strings.Contains(row, "Git cache: 84.0 MB") {
		t.Errorf("the shop row lacks its mirror line: %s", row)
	}
	list.lacks(t, "Git cache: 5.0 MB")
}
