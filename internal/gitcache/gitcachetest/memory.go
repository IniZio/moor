// Package gitcachetest holds an in-memory git mirror store that passes the same cases as the database one.
package gitcachetest

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

type Memory struct {
	mu   sync.Mutex
	rows []domain.MirrorRow
}

func NewMemory() *Memory { return &Memory{} }

func lower(r domain.Repo) domain.Repo {
	return domain.Repo{Host: domain.RepoHost(strings.ToLower(string(r.Host))), Path: domain.RepoPath(strings.ToLower(string(r.Path)))}
}

func (s *Memory) SaveGitMirrors(_ context.Context, machine domain.RunnerID, rows []domain.MirrorRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := map[domain.Repo]domain.MirrorRow{}
	s.rows = slices.DeleteFunc(s.rows, func(r domain.MirrorRow) bool {
		if r.Machine == machine {
			old[r.Repo] = r
		}
		return r.Machine == machine
	})
	for _, r := range rows {
		r.Machine, r.Repo = machine, lower(r.Repo)
		if prev, ok := old[r.Repo]; ok && prev.UsedAt.After(r.UsedAt) {
			r.UsedAt = prev.UsedAt
		}
		s.rows = append(s.rows, r)
	}
	return nil
}

func (s *Memory) sorted(keep func(domain.MirrorRow) bool) []domain.MirrorRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.DeleteFunc(slices.Clone(s.rows), func(r domain.MirrorRow) bool { return !keep(r) })
	slices.SortFunc(out, func(a, b domain.MirrorRow) int {
		return cmp.Or(cmp.Compare(a.Repo.Host, b.Repo.Host), cmp.Compare(a.Repo.Path, b.Repo.Path), cmp.Compare(a.Machine, b.Machine))
	})
	return out
}

func (s *Memory) GitMirrors(_ context.Context, machine domain.RunnerID) ([]domain.MirrorRow, error) {
	return s.sorted(func(r domain.MirrorRow) bool { return r.Machine == machine }), nil
}

func (s *Memory) AllGitMirrors(context.Context) ([]domain.MirrorRow, error) {
	return s.sorted(func(domain.MirrorRow) bool { return true }), nil
}

func (s *Memory) DropGitMirrors(_ context.Context, machine domain.RunnerID, repos []domain.Repo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = slices.DeleteFunc(s.rows, func(r domain.MirrorRow) bool {
		return r.Machine == machine && slices.ContainsFunc(repos, func(o domain.Repo) bool { return lower(o) == r.Repo })
	})
	return nil
}
