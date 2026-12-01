// Package gitcache keeps the portal's rows of the git mirrors each machine holds, from what its runner lists, and
// decides which mirrors go. The runner removes them and keeps one a container mounts.
package gitcache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Store keeps the git_mirrors rows, as storetest.GitMirrorStore says.
type Store interface {
	SaveGitMirrors(ctx context.Context, machine domain.RunnerID, rows []domain.MirrorRow) error
	GitMirrors(ctx context.Context, machine domain.RunnerID) ([]domain.MirrorRow, error)
	AllGitMirrors(ctx context.Context) ([]domain.MirrorRow, error)
	DropGitMirrors(ctx context.Context, machine domain.RunnerID, repos []domain.Repo) error
}

type Allowed interface {
	Allowed(ctx context.Context) ([]domain.Repo, error)
}

type Clock interface {
	Now() time.Time
}

// Machine is one machine's runner over its link: the mirrors it holds, with those a container mounts, and a removal
// that keeps any a container mounts and names them busy.
type Machine interface {
	ListGitMirrors(ctx context.Context) (rows []domain.MirrorRow, busy []domain.Repo, err error)
	RemoveGitMirrors(ctx context.Context, repos []domain.Repo) (busy []domain.Repo, err error)
}

// Config holds the limits removals are judged by, which the portal's configuration sets.
type Config struct {
	Store   Store
	Allowed Allowed
	Clock   Clock
	Limits  domain.GitCacheLimits
	Log     *slog.Logger
}

type Service struct{ cfg Config }

func New(cfg Config) *Service {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	return &Service{cfg: cfg}
}

// Mirrors lists every machine's rows, for the Repositories screen.
func (s *Service) Mirrors(ctx context.Context) ([]domain.MirrorRow, error) {
	rows, err := s.cfg.Store.AllGitMirrors(ctx)
	if err != nil {
		return nil, fmt.Errorf("git mirrors: %w", err)
	}
	return rows, nil
}

// Tidy records what the machine lists, then asks it to remove the mirrors domain.MirrorRemovals names. A mirror a
// container mounts stays, row and all, and is judged again on a later call; a removed one loses its row.
func (s *Service) Tidy(ctx context.Context, machine domain.RunnerID, m Machine) error {
	listed, mounted, err := m.ListGitMirrors(ctx)
	if err != nil {
		return fmt.Errorf("list the git mirrors of %s: %w", machine, err)
	}
	for i := range listed {
		listed[i].Machine = machine
	}
	if err := s.cfg.Store.SaveGitMirrors(ctx, machine, listed); err != nil {
		return fmt.Errorf("save the git mirrors of %s: %w", machine, err)
	}
	rows, err := s.cfg.Store.GitMirrors(ctx, machine)
	if err != nil {
		return fmt.Errorf("git mirrors of %s: %w", machine, err)
	}
	var ask []domain.Repo
	for _, r := range domain.MirrorRemovals(rows, s.allowed(ctx), s.cfg.Clock.Now(), s.cfg.Limits) {
		if slices.ContainsFunc(mounted, sameMirror(r.Row.Repo)) {
			continue
		}
		s.cfg.Log.Info("removing a git mirror", "machine", machine, "repo", domain.MirrorKey(r.Row.Repo), "reason", r.Reason, "why", r.Why)
		ask = append(ask, r.Row.Repo)
	}
	if len(ask) == 0 {
		return nil
	}
	busy, err := m.RemoveGitMirrors(ctx, ask)
	if err != nil {
		return fmt.Errorf("remove git mirrors on %s: %w", machine, err)
	}
	gone := slices.DeleteFunc(ask, func(r domain.Repo) bool { return slices.ContainsFunc(busy, sameMirror(r)) })
	if err := s.cfg.Store.DropGitMirrors(ctx, machine, gone); err != nil {
		return fmt.Errorf("drop the rows of removed git mirrors on %s: %w", machine, err)
	}
	return nil
}

func sameMirror(r domain.Repo) func(domain.Repo) bool {
	return func(o domain.Repo) bool { return domain.MirrorKey(o) == domain.MirrorKey(r) }
}

// allowed is the app's repositories, nil when they cannot be read, so no mirror is judged on a list that is not there.
func (s *Service) allowed(ctx context.Context) []domain.Repo {
	got, err := s.cfg.Allowed.Allowed(ctx)
	if err != nil {
		if !errors.Is(err, domain.ErrNoRepositoryList) {
			s.cfg.Log.Warn("git mirrors judged without the app's repositories", "err", err)
		}
		return nil
	}
	if got == nil {
		return []domain.Repo{}
	}
	return got
}
