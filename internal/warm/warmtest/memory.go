// Package warmtest holds an in-memory warm state store that passes the same cases as the database one.
package warmtest

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

type Memory struct {
	mu   sync.Mutex
	rows []domain.WarmRow
	ran  []ran
}

type ran struct {
	place domain.WarmPlace
	at    time.Time
}

func NewMemory() *Memory { return &Memory{} }

func samePair(w domain.WarmRow, repo domain.Repo, m domain.RunnerID) bool {
	return w.Repo == repo && w.Machine == m
}

// adopt hands the wanted row's Box to every stored row that already covers its key, and reports whether any did.
func (s *Memory) adopt(w domain.WarmRow) bool {
	have := false
	for i, r := range s.rows {
		if samePair(r, w.Repo, w.Machine) && (r.Key == w.Key || w.Key == domain.BaseKey(w.Key) && domain.BaseKey(r.Key) == w.Key) {
			have = true
			s.rows[i].Box = cmp.Or(r.Box, w.Box)
		}
	}
	return have
}

// pairUsedAt is the latest use of any row of the repository on the machine, or the zero time.
func (s *Memory) pairUsedAt(repo domain.Repo, m domain.RunnerID) time.Time {
	var pair time.Time
	for _, r := range s.rows {
		if samePair(r, repo, m) && r.UsedAt.After(pair) {
			pair = r.UsedAt
		}
	}
	return pair
}

func (s *Memory) QueueWarm(_ context.Context, w domain.WarmRow) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.adopt(w) {
		return false, nil
	}
	s.rows = slices.DeleteFunc(s.rows, func(r domain.WarmRow) bool { return samePair(r, w.Repo, w.Machine) && r.Phase == domain.WarmQueued })
	if w.Phase.Preparing() && slices.ContainsFunc(s.rows, func(r domain.WarmRow) bool { return samePair(r, w.Repo, w.Machine) && r.Phase.Preparing() }) {
		return false, nil
	}
	used := cmp.Or(s.pairUsedAt(w.Repo, w.Machine), w.UsedAt, s.lastRan(w.Repo, w.Machine), w.QueuedAt)
	w.Phase, w.UsedAt, w.Image, w.Volume, w.Failure, w.BuiltAt = cmp.Or(w.Phase, domain.WarmQueued), used, "", "", "", time.Time{}
	s.rows = append(s.rows, w)
	return true, nil
}

func (s *Memory) lastRan(repo domain.Repo, m domain.RunnerID) time.Time {
	var last time.Time
	for _, r := range s.ran {
		if r.place == (domain.WarmPlace{Repo: repo, Machine: m}) && r.at.After(last) {
			last = r.at
		}
	}
	return last
}

func (s *Memory) ClaimWarm(_ context.Context, w domain.WarmRow) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.rows, func(r domain.WarmRow) bool {
		return samePair(r, w.Repo, w.Machine) && r.Key == w.Key && r.Phase == domain.WarmQueued
	})
	if i < 0 || slices.ContainsFunc(s.rows, func(r domain.WarmRow) bool { return r.Machine == w.Machine && r.Phase.UnderWay() }) {
		return false, nil
	}
	s.rows[i].Phase, s.rows[i].Task, s.rows[i].QueuedAt = domain.WarmPreparing, w.Task, w.QueuedAt
	return true, nil
}

func (s *Memory) NextWarm(_ context.Context, m domain.RunnerID) (domain.WarmRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pick := -1
	for i, r := range s.rows {
		switch {
		case r.Machine != m:
		case r.Phase == domain.WarmBuilding:
			return r, true, nil
		case r.Phase == domain.WarmQueued && (pick < 0 || r.QueuedAt.Before(s.rows[pick].QueuedAt)):
			pick = i
		}
	}
	if pick < 0 {
		return domain.WarmRow{}, false, nil
	}
	s.rows[pick].Phase = domain.WarmBuilding
	s.rows[pick].StartedAt = time.Now().UTC()
	return s.rows[pick], true, nil
}

func (s *Memory) EndWarm(ctx context.Context, w domain.WarmRow) error {
	_, err := s.MoveWarm(ctx, domain.WarmBuilding, w)
	return err
}

func (s *Memory) MoveWarm(_ context.Context, from domain.WarmPhase, w domain.WarmRow) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.rows {
		if !samePair(r, w.Repo, w.Machine) || r.Key != w.Key || r.Phase != from {
			continue
		}
		r.Phase, r.Image, r.Volume, r.Failure, r.BuiltAt = w.Phase, w.Image, w.Volume, w.Failure, time.Time{}
		r.Output, r.ImageBytes, r.EndedAt = w.Output, w.ImageBytes, time.Time{}
		if !w.Phase.Preparing() {
			r.EndedAt = cmp.Or(w.EndedAt, time.Now().UTC())
		}
		r.Commit = cmp.Or(w.Commit, r.Commit)
		if w.Phase != domain.WarmFailed {
			r.BuiltAt = w.BuiltAt
		}
		s.rows[i] = r
		return true, nil
	}
	return false, nil
}

func (s *Memory) WarmStates(_ context.Context, repo domain.Repo, m domain.RunnerID) ([]domain.WarmRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.WarmRow
	for _, r := range s.rows {
		if samePair(r, repo, m) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.WarmRow) int { return b.QueuedAt.Compare(a.QueuedAt) })
	return out, nil
}

func (s *Memory) AllWarm(context.Context) ([]domain.WarmRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.rows)
	slices.SortStableFunc(out, func(a, b domain.WarmRow) int {
		return cmp.Or(cmp.Compare(a.Repo.String(), b.Repo.String()), cmp.Compare(a.Machine, b.Machine), b.QueuedAt.Compare(a.QueuedAt), cmp.Compare(a.Key, b.Key))
	})
	return out, nil
}

func (s *Memory) WarmBuilds(context.Context) ([]domain.WarmRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.WarmRow
	for _, r := range s.rows {
		if r.Phase == domain.WarmBuilding {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Memory) UsedWarm(_ context.Context, repo domain.Repo, m domain.RunnerID, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.rows {
		if samePair(s.rows[i], repo, m) {
			s.rows[i].UsedAt = at
		}
	}
	return nil
}

func (s *Memory) DropQueuedWarm(_ context.Context, repo domain.Repo, m domain.RunnerID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = slices.DeleteFunc(s.rows, func(r domain.WarmRow) bool { return samePair(r, repo, m) && r.Phase == domain.WarmQueued })
	return nil
}

func (s *Memory) WarmPlaces(_ context.Context, since time.Time) ([]domain.WarmPlace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.WarmPlace
	for _, r := range s.rows {
		p := domain.WarmPlace{Repo: r.Repo, Machine: r.Machine}
		if !r.UsedAt.Before(since) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b domain.WarmPlace) int {
		return cmp.Or(cmp.Compare(a.Repo.String(), b.Repo.String()), cmp.Compare(a.Machine, b.Machine))
	})
	return out, nil
}

// Ran records that a task of the repository ran on the machine at the time, as the task store would show it.
func (s *Memory) Ran(repo domain.Repo, m domain.RunnerID, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ran = append(s.ran, ran{place: domain.WarmPlace{Repo: repo, Machine: m}, at: at})
}

func (s *Memory) TaskPlaces(_ context.Context, since time.Time) ([]domain.WarmPlace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.WarmPlace
	for _, r := range s.ran {
		if !r.at.Before(since) && !slices.Contains(out, r.place) {
			out = append(out, r.place)
		}
	}
	return out, nil
}

func (s *Memory) MachineWarm(_ context.Context, m domain.RunnerID) ([]domain.WarmRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.WarmRow
	for _, r := range s.rows {
		if r.Machine == m {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.WarmRow) int {
		return cmp.Or(cmp.Compare(a.Repo.String(), b.Repo.String()), b.QueuedAt.Compare(a.QueuedAt), cmp.Compare(a.Key, b.Key))
	})
	return out, nil
}

func (s *Memory) DropWarm(_ context.Context, repo domain.Repo, m domain.RunnerID, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = slices.DeleteFunc(s.rows, func(r domain.WarmRow) bool {
		return samePair(r, repo, m) && !r.Phase.UnderWay() && slices.Contains(keys, r.Key)
	})
	return nil
}
