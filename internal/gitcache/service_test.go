package gitcache_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/gitcache"
	"github.com/IniZio/moor/internal/gitcache/gitcachetest"
)

var (
	now  = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	shop = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	docs = domain.Repo{Host: "github.com", Path: "example-org/docs"}
	api  = domain.Repo{Host: "github.com", Path: "example-org/api"}
)

type clock struct{}

func (clock) Now() time.Time { return now }

type allowed struct {
	repos []domain.Repo
	err   error
}

func (a allowed) Allowed(context.Context) ([]domain.Repo, error) { return a.repos, a.err }

// machine is a runner's mirrors: removal takes each that no container mounts, as the Docker host does.
type machine struct {
	rows    []domain.MirrorRow
	mounted []domain.Repo
	asked   [][]domain.Repo
	listErr error
}

func (m *machine) ListGitMirrors(context.Context) ([]domain.MirrorRow, []domain.Repo, error) {
	return slices.Clone(m.rows), slices.Clone(m.mounted), m.listErr
}

func (m *machine) RemoveGitMirrors(_ context.Context, repos []domain.Repo) ([]domain.Repo, error) {
	m.asked = append(m.asked, slices.Clone(repos))
	var busy []domain.Repo
	for _, r := range repos {
		if slices.Contains(m.mounted, r) {
			busy = append(busy, r)
			continue
		}
		m.rows = slices.DeleteFunc(m.rows, func(row domain.MirrorRow) bool { return row.Repo == r })
	}
	return busy, nil
}

func mirror(repo domain.Repo, usedDaysAgo int, size int64) domain.MirrorRow {
	used := now.Add(-time.Duration(usedDaysAgo) * 24 * time.Hour)
	return domain.MirrorRow{Repo: repo, Branch: "main", Tip: "8d1e04f0", SizeBytes: size, Packs: 1, FilledAt: used, RefreshedAt: used, UsedAt: used}
}

func service(store gitcache.Store, a allowed, lim domain.GitCacheLimits) *gitcache.Service {
	return gitcache.New(gitcache.Config{Store: store, Allowed: a, Clock: clock{}, Limits: lim})
}

func held(t *testing.T, store *gitcachetest.Memory) []domain.Repo {
	t.Helper()
	rows, err := store.GitMirrors(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.Repo
	for _, r := range rows {
		out = append(out, r.Repo)
	}
	return out
}

func TestTheListedMirrorsBecomeTheMachinesRowsAndAMirrorNoLongerListedLosesItsRow(t *testing.T) {
	store, m := gitcachetest.NewMemory(), &machine{rows: []domain.MirrorRow{mirror(shop, 1, 10), mirror(docs, 2, 10)}}
	s := service(store, allowed{repos: []domain.Repo{shop, docs}}, domain.DefaultGitCacheLimits())
	if err := s.Tidy(context.Background(), "m1", m.ListGitMirrors, m.RemoveGitMirrors); err != nil {
		t.Fatal(err)
	}
	if got := held(t, store); !slices.Equal(got, []domain.Repo{docs, shop}) {
		t.Errorf("rows %v, want docs and shop", got)
	}
	m.rows = m.rows[:1]
	if err := s.Tidy(context.Background(), "m1", m.ListGitMirrors, m.RemoveGitMirrors); err != nil {
		t.Fatal(err)
	}
	if got := held(t, store); !slices.Equal(got, []domain.Repo{shop}) || len(m.asked) != 0 {
		t.Errorf("rows %v after docs went by itself, asked %v; want shop alone and no removal", got, m.asked)
	}
}

func TestAMirrorUnusedForTheLimitOrOfARepositoryTheAppLeftIsRemovedAndItsRowDropped(t *testing.T) {
	store := gitcachetest.NewMemory()
	m := &machine{rows: []domain.MirrorRow{mirror(shop, 1, 10), mirror(docs, 31, 10), mirror(api, 1, 10)}}
	s := service(store, allowed{repos: []domain.Repo{shop, docs}}, domain.DefaultGitCacheLimits())
	if err := s.Tidy(context.Background(), "m1", m.ListGitMirrors, m.RemoveGitMirrors); err != nil {
		t.Fatal(err)
	}
	if len(m.asked) != 1 || !slices.Equal(m.asked[0], []domain.Repo{api, docs}) {
		t.Errorf("the machine was asked to remove %v, want api (left the app) and docs (unused 31 days)", m.asked)
	}
	if got := held(t, store); !slices.Equal(got, []domain.Repo{shop}) {
		t.Errorf("rows %v, want shop alone", got)
	}
}

func TestWithTheAppsRepositoriesUnknownNoMirrorIsRemovedForLeavingTheApp(t *testing.T) {
	for _, err := range []error{domain.ErrNoRepositoryList, errors.New("the forge answered 502")} {
		store, m := gitcachetest.NewMemory(), &machine{rows: []domain.MirrorRow{mirror(api, 1, 10), mirror(docs, 31, 10)}}
		if err := service(store, allowed{err: err}, domain.DefaultGitCacheLimits()).Tidy(context.Background(), "m1", m.ListGitMirrors, m.RemoveGitMirrors); err != nil {
			t.Fatal(err)
		}
		if len(m.asked) != 1 || !slices.Equal(m.asked[0], []domain.Repo{docs}) {
			t.Errorf("with %v the machine was asked to remove %v, want the unused docs alone", err, m.asked)
		}
	}
}

func TestAnAppWithNoRepositoryLeavesNoMirror(t *testing.T) {
	store, m := gitcachetest.NewMemory(), &machine{rows: []domain.MirrorRow{mirror(api, 1, 10)}}
	if err := service(store, allowed{repos: nil}, domain.DefaultGitCacheLimits()).Tidy(context.Background(), "m1", m.ListGitMirrors, m.RemoveGitMirrors); err != nil {
		t.Fatal(err)
	}
	if len(m.asked) != 1 || !slices.Equal(m.asked[0], []domain.Repo{api}) {
		t.Errorf("the machine was asked to remove %v, want api", m.asked)
	}
}

func TestOverTheBudgetTheLeastRecentlyUsedMirrorsGoFirst(t *testing.T) {
	store := gitcachetest.NewMemory()
	m := &machine{rows: []domain.MirrorRow{mirror(shop, 1, 8<<30), mirror(docs, 5, 8<<30), mirror(api, 3, 8<<30)}}
	lim := domain.DefaultGitCacheLimits()
	lim.Budget = 17 << 30
	if err := service(store, allowed{repos: []domain.Repo{shop, docs, api}}, lim).Tidy(context.Background(), "m1", m.ListGitMirrors, m.RemoveGitMirrors); err != nil {
		t.Fatal(err)
	}
	if len(m.asked) != 1 || !slices.Equal(m.asked[0], []domain.Repo{docs}) {
		t.Errorf("the machine was asked to remove %v, want docs, the least recently used", m.asked)
	}
	if got := held(t, store); !slices.Equal(got, []domain.Repo{api, shop}) {
		t.Errorf("rows %v, want api and shop", got)
	}
}

func TestAMirrorAContainerMountsKeepsItsRowAndIsTriedAgainOnceFree(t *testing.T) {
	for _, atRemoval := range []bool{false, true} {
		store := gitcachetest.NewMemory()
		m := &machine{rows: []domain.MirrorRow{mirror(docs, 40, 10)}, mounted: []domain.Repo{docs}}
		list := m.ListGitMirrors
		if atRemoval {
			list = listedFree(m)
		}
		s := service(store, allowed{repos: []domain.Repo{docs}}, domain.DefaultGitCacheLimits())
		tidy(t, s, list, m)
		if got := held(t, store); !slices.Equal(got, []domain.Repo{docs}) {
			t.Errorf("busy at removal %v: rows %v, want docs kept", atRemoval, got)
		}
		m.mounted = nil
		tidy(t, s, list, m)
		if got := held(t, store); len(got) != 0 {
			t.Errorf("busy at removal %v: rows %v once free, want none", atRemoval, got)
		}
	}
}

func tidy(t *testing.T, s *gitcache.Service, list func(context.Context) ([]domain.MirrorRow, []domain.Repo, error), m *machine) {
	t.Helper()
	if err := s.Tidy(context.Background(), "m1", list, m.RemoveGitMirrors); err != nil {
		t.Fatal(err)
	}
}

// listedFree lists no mirror as mounted, as when a task starts between the list and the removal.
func listedFree(m *machine) func(context.Context) ([]domain.MirrorRow, []domain.Repo, error) {
	return func(ctx context.Context) ([]domain.MirrorRow, []domain.Repo, error) {
		rows, _, err := m.ListGitMirrors(ctx)
		return rows, nil, err
	}
}

func TestAFailedListChangesNoRow(t *testing.T) {
	store := gitcachetest.NewMemory()
	if err := store.SaveGitMirrors(context.Background(), "m1", []domain.MirrorRow{mirror(shop, 1, 10)}); err != nil {
		t.Fatal(err)
	}
	m := &machine{listErr: fmt.Errorf("the runner went away")}
	if err := service(store, allowed{}, domain.DefaultGitCacheLimits()).Tidy(context.Background(), "m1", m.ListGitMirrors, m.RemoveGitMirrors); err == nil {
		t.Error("a failed list was not reported")
	}
	if got := held(t, store); !slices.Equal(got, []domain.Repo{shop}) {
		t.Errorf("rows %v, want shop kept", got)
	}
}
