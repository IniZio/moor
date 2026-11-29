// Package warm decides when a machine builds a repository's warm state and which one a task starts from. The runner
// builds and starts. The queue is here, in the store, so every replica can add to it and only a machine's link holder
// takes from it.
package warm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Recent is how long after its last task there a repository keeps being built on a machine.
const Recent = 30 * 24 * time.Hour

type Config struct {
	Store   Store
	Forge   Forge
	Home    Home
	Allowed Allowed
	Clock   Clock
	// BoxImage is the toolbox image the portal names for tasks, part of every key.
	BoxImage string
	Log      *slog.Logger
}

type Service struct {
	cfg Config
	ctx context.Context
	wg  sync.WaitGroup
}

func New(cfg Config) *Service {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	return &Service{cfg: cfg, ctx: context.Background()}
}

// Start makes ctx the one the background queuing runs on and sweeps once, since a new toolbox image changes every
// key. Wait waits for what is under way.
func (s *Service) Start(ctx context.Context) {
	s.ctx = ctx
	s.Soon()
}

func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) background(fn func(ctx context.Context) error) {
	s.wg.Go(func() {
		if err := fn(s.ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.cfg.Log.Warn("warm state", "err", err)
		}
	})
}

// Soon sweeps in the background, as a home push does.
func (s *Service) Soon() { s.background(s.Sweep) }

// Sweep queues a build of the current key for each allowed repository on each machine that ran a task on it lately.
// A key a machine has already is not queued again.
func (s *Service) Sweep(ctx context.Context) error {
	byRepo, err := s.recent(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for repo, machines := range byRepo {
		errs = append(errs, s.queue(ctx, repo, machines, time.Time{}))
	}
	return errors.Join(errs...)
}

// Pushed queues the new key of a repository after a push to its default branch, as the webhook tells it.
func (s *Service) Pushed(repo domain.Repo, branch string) {
	s.background(func(ctx context.Context) error {
		byRepo, err := s.recent(ctx)
		if err != nil || len(byRepo[repo]) == 0 {
			return err
		}
		return s.queueOn(ctx, repo, byRepo[repo], time.Time{}, func(h domain.WarmHead) bool { return h.Branch == branch })
	})
}

// recent is the allowed repositories with the machines that ran a task on them within Recent.
func (s *Service) recent(ctx context.Context) (map[domain.Repo][]domain.RunnerID, error) {
	places, err := s.cfg.Store.WarmPlaces(ctx, s.cfg.Clock.Now().Add(-Recent))
	if err != nil {
		return nil, fmt.Errorf("recent warm places: %w", err)
	}
	allowed, err := s.cfg.Allowed.Allowed(ctx)
	if err != nil {
		return nil, fmt.Errorf("allowed repositories: %w", err)
	}
	out := map[domain.Repo][]domain.RunnerID{}
	for _, p := range places {
		if slices.Contains(allowed, p.Repo) {
			out[p.Repo] = append(out[p.Repo], p.Machine)
		}
	}
	return out, nil
}

func (s *Service) queue(ctx context.Context, repo domain.Repo, machines []domain.RunnerID, used time.Time) error {
	return s.queueOn(ctx, repo, machines, used, func(domain.WarmHead) bool { return true })
}

// queueOn reads the key of the repository now and queues it on each machine, when the head passes when. A repository
// with no setup line and no patches gets no build, and its queued ones are dropped.
func (s *Service) queueOn(ctx context.Context, repo domain.Repo, machines []domain.RunnerID, used time.Time, when func(domain.WarmHead) bool) error {
	home, err := s.cfg.Home.Repository("", repo)
	if err != nil {
		return fmt.Errorf("the team's home for %s: %w", repo, err)
	}
	if home.Bare() {
		var errs []error
		for _, m := range machines {
			errs = append(errs, s.cfg.Store.DropQueuedWarm(ctx, repo, m))
		}
		return errors.Join(errs...)
	}
	head, err := s.cfg.Forge.DefaultHead(ctx, repo)
	if err != nil {
		return fmt.Errorf("the default branch of %s: %w", repo, err)
	}
	if !when(head) {
		return nil
	}
	key := domain.WarmInputs{Repo: repo, Files: head.Files, Patches: home.Patches, Setup: home.Setup, BoxImage: s.cfg.BoxImage}.Key()
	now := s.cfg.Clock.Now()
	var errs []error
	for _, m := range machines {
		row := domain.WarmRow{Repo: repo, Machine: m, Key: key, Branch: head.Branch, Commit: head.Commit, HomeCommit: home.Commit, QueuedAt: now, UsedAt: used}
		added, err := s.cfg.Store.QueueWarm(ctx, row)
		if added {
			s.cfg.Log.Info("warm build queued", "repo", repo, "machine", m, "key", key[:12], "commit", head.Commit.Short())
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Pick is the warm state a task of the repository starts from on the machine, and why none when it starts cold.
// warmOK is false for a runner too old to start from one. A machine with no row for the repository queues its first
// build in the background, so the task never waits for it.
func (s *Service) Pick(ctx context.Context, repo domain.Repo, machine domain.RunnerID, warmOK bool) domain.WarmPick {
	now := s.cfg.Clock.Now()
	if err := s.cfg.Store.UsedWarm(ctx, repo, machine, now); err != nil {
		s.cfg.Log.Warn("warm state use not recorded", "repo", repo, "machine", machine, "err", err)
	}
	if home, err := s.cfg.Home.Repository("", repo); err == nil && home.Bare() {
		return domain.WarmPick{Cold: domain.ColdNoSetup}
	}
	rows, err := s.cfg.Store.WarmStates(ctx, repo, machine)
	if err != nil {
		return domain.WarmPick{Cold: "the warm states could not be read: " + err.Error()}
	}
	if warmOK && len(rows) == 0 {
		s.background(func(ctx context.Context) error { return s.queue(ctx, repo, []domain.RunnerID{machine}, now) })
	}
	return domain.PickWarm(rows, warmOK)
}

// Next is the build the machine runs now, with the setup line and patches of the home its key was read at. A build
// already building is given again, which the runner joins.
func (s *Service) Next(ctx context.Context, machine domain.RunnerID) (domain.WarmBuild, bool, error) {
	row, ok, err := s.cfg.Store.NextWarm(ctx, machine)
	if err != nil || !ok {
		return domain.WarmBuild{}, false, err //nolint:wrapcheck // the store names the machine
	}
	home, err := s.cfg.Home.Repository(row.HomeCommit, row.Repo)
	if err != nil {
		return domain.WarmBuild{}, false, fmt.Errorf("the team's home for the warm build of %s: %w", row.Repo, err)
	}
	return domain.WarmBuild{Row: row, Setup: home.Setup, Patches: home.Patches}, true, nil
}

// Done records how a build ended: the state the runner made, or the reason it failed. A failure keeps the last ready
// state for the tasks.
func (s *Service) Done(ctx context.Context, b domain.WarmBuild, got domain.WarmState, failure string) error {
	row := b.Row
	if failure != "" {
		row.Phase, row.Failure = domain.WarmFailed, failure
	} else {
		row.Phase, row.Image, row.Volume, row.Commit, row.BuiltAt = domain.WarmReady, got.Image, got.Volume, domain.Commit(got.Commit), got.BuiltAt
	}
	s.cfg.Log.Info("warm build ended", "repo", row.Repo, "machine", row.Machine, "key", row.Key[:min(12, len(row.Key))], "state", row.Phase, "failure", row.Failure)
	return s.cfg.Store.EndWarm(ctx, row) //nolint:wrapcheck // the store names the build
}
