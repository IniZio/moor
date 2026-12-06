package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// RepoList keeps each replica's last good list of the repositories the app is installed on, and why a fetch failed.
type RepoList struct {
	lister domain.RepositoryLister
	clock  Clock
	joined func([]domain.Repo)
	// fetching lets one fetch run at a time, so two that end out of order cannot step back.
	fetching sync.Mutex
	mu       sync.Mutex
	cur      domain.RepositoryList
}

// NewRepoList tells joined of what each fetch adds to the last good list; the first good list adds nothing.
func NewRepoList(lister domain.RepositoryLister, clock Clock, joined func([]domain.Repo)) *RepoList {
	return &RepoList{lister: lister, clock: clock, joined: joined}
}

// List is the list as last fetched, fetching it first when no fetch has worked yet.
func (l *RepoList) List(ctx context.Context) domain.RepositoryList {
	if cur := l.snapshot(); !cur.FetchedAt.IsZero() {
		return cur
	}
	l.Refresh(ctx)
	return l.snapshot()
}

// Allowed lists the repositories as last fetched. Before any fetch worked it says why there is no list.
func (l *RepoList) Allowed(ctx context.Context) ([]domain.Repo, error) {
	cur := l.List(ctx)
	if cur.FetchedAt.IsZero() {
		return nil, fmt.Errorf("%w: %s", domain.ErrNoRepositoryList, cur.Failure)
	}
	return cur.Repos, nil
}

func (l *RepoList) Note(ctx context.Context) string { return l.List(ctx).Note(l.clock.Now()) }

// Refresh fetches the list once and tells joined of the repositories it adds. A failure is kept for Note.
func (l *RepoList) Refresh(ctx context.Context) {
	l.fetching.Lock()
	defer l.fetching.Unlock()
	repos, err := l.lister.Repositories(ctx)
	l.mu.Lock()
	if err != nil {
		l.cur.Failure, l.cur.NotConnected = err.Error(), errors.Is(err, domain.ErrNotConnected)
		l.mu.Unlock()
		return
	}
	prev, had := l.cur.Repos, !l.cur.FetchedAt.IsZero()
	l.cur = domain.RepositoryList{Repos: repos, FetchedAt: l.clock.Now()}
	l.mu.Unlock()
	var added []domain.Repo
	for _, r := range repos {
		if had && !slices.Contains(prev, r) && !slices.Contains(added, r) {
			added = append(added, r)
		}
	}
	if len(added) > 0 && l.joined != nil {
		l.joined(added)
	}
}

// Loop refreshes the list every interval until ctx ends.
func (l *RepoList) Loop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.Refresh(ctx)
		}
	}
}

func (l *RepoList) snapshot() domain.RepositoryList {
	l.mu.Lock()
	defer l.mu.Unlock()
	return domain.RepositoryList{Repos: slices.Clone(l.cur.Repos), FetchedAt: l.cur.FetchedAt, Failure: l.cur.Failure, NotConnected: l.cur.NotConnected}
}
