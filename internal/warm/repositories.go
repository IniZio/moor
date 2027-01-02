package warm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

func repoKey(r domain.Repo) string { return strings.ToLower(r.String()) }

// Repositories lists each repository that is on the allowed list or has a folder in the team's home, by name, with
// its facts and its warm rows on each machine that is not revoked.
func (s *Service) Repositories(ctx context.Context) ([]domain.RepositoryInfo, error) {
	allowed, err := s.cfg.Allowed.Allowed(ctx)
	if err != nil && !errors.Is(err, domain.ErrNoRepositoryList) {
		return nil, fmt.Errorf("allowed repositories: %w", err)
	}
	folders, folderErr := s.cfg.Home.Folders()
	all, err := s.cfg.Store.AllWarm(ctx)
	if err != nil {
		return nil, fmt.Errorf("warm states: %w", err)
	}
	machines, err := s.machineList(ctx)
	if err != nil {
		return nil, err
	}
	mirrors, err := s.mirrors(ctx)
	if err != nil {
		return nil, err
	}
	byRepo := map[string]domain.RepositoryInfo{}
	for _, r := range allowed {
		byRepo[repoKey(r)] = domain.RepositoryInfo{Repo: r, Allowed: true}
	}
	for _, r := range folders {
		info, ok := byRepo[repoKey(r)]
		if !ok {
			info.Repo = r
		}
		info.HasFolder = true
		byRepo[repoKey(r)] = info
	}
	out := make([]domain.RepositoryInfo, 0, len(byRepo))
	for _, info := range byRepo {
		out = append(out, s.describe(info, folderErr, machines, all, mirrors))
	}
	slices.SortFunc(out, func(a, b domain.RepositoryInfo) int { return cmp.Compare(repoKey(a.Repo), repoKey(b.Repo)) })
	return out, nil
}

func (s *Service) Repository(ctx context.Context, repo domain.Repo) (domain.RepositoryInfo, error) {
	all, err := s.Repositories(ctx)
	if err != nil {
		return domain.RepositoryInfo{}, err
	}
	for _, info := range all {
		if repoKey(info.Repo) == repoKey(repo) {
			return info, nil
		}
	}
	return domain.RepositoryInfo{}, domain.ErrNotFound
}

func (s *Service) describe(info domain.RepositoryInfo, folderErr error, machines []domain.Machine, all []domain.WarmRow, mirrors []domain.MirrorRow) domain.RepositoryInfo {
	if home, err := s.cfg.Home.Repository("", info.Repo); err != nil {
		info.HomeError = err.Error()
	} else if folderErr != nil {
		info.HomeError = folderErr.Error()
	} else {
		info.Setup, info.HomeCommit, info.Skills = home.Setup, home.Commit, home.Skills
	}
	now := s.cfg.Clock.Now()
	for _, m := range machines {
		rm := domain.RepositoryMachine{Machine: m.ID, Name: cmp.Or(m.Name, string(m.ID)), State: m.State(now)}
		for _, w := range all {
			if w.Machine == m.ID && repoKey(w.Repo) == repoKey(info.Repo) {
				rm.Rows = append(rm.Rows, w)
			}
		}
		rm.Mirror = mirrorOf(mirrors, m.ID, info.Repo)
		info.Machines = append(info.Machines, rm)
	}
	return info
}

func (s *Service) mirrors(ctx context.Context) ([]domain.MirrorRow, error) {
	if s.cfg.Mirrors == nil {
		return nil, nil
	}
	rows, err := s.cfg.Mirrors.AllGitMirrors(ctx)
	if err != nil {
		return nil, fmt.Errorf("git mirrors: %w", err)
	}
	return rows, nil
}

func mirrorOf(rows []domain.MirrorRow, machine domain.RunnerID, repo domain.Repo) *domain.MirrorRow {
	for i, g := range rows {
		if g.Machine == machine && repoKey(g.Repo) == repoKey(repo) {
			return &rows[i]
		}
	}
	return nil
}

func (s *Service) machineList(ctx context.Context) ([]domain.Machine, error) {
	if s.cfg.Machines == nil {
		return nil, nil
	}
	ms, err := s.cfg.Machines.Machines(ctx)
	if err != nil {
		return nil, fmt.Errorf("hosts: %w", err)
	}
	now := s.cfg.Clock.Now()
	return slices.DeleteFunc(ms, func(m domain.Machine) bool {
		st := m.State(now)
		return st == domain.MachineRevoked || st == domain.MachineJoining
	}), nil
}

// BuildNow queues a build of the repository's current key on every machine with a link, though a ready state with the
// key exists. A machine already queued or building that key is left alone and named in Busy. by starts the Prepare tasks.
func (s *Service) BuildNow(ctx context.Context, repo domain.Repo, by domain.Person) (domain.BuildQueued, error) {
	return s.BuildNowFor(ctx, repo, by, "", 0)
}

// BuildNowFor is BuildNow for the thread task asked, whose Apply of ask apply queued it: each Prepare task it starts
// is marked with both, so the thread is told once how they ended. A build that is no task carries no mark.
func (s *Service) BuildNowFor(ctx context.Context, repo domain.Repo, by domain.Person, asked domain.TaskID, apply int64) (domain.BuildQueued, error) {
	repo, home, linked, err := s.buildPlace(ctx, repo)
	if err != nil {
		return domain.BuildQueued{}, err
	}
	head, in, err := s.currentInputs(ctx, repo, home)
	if err != nil {
		return domain.BuildQueued{}, err
	}
	now := s.cfg.Clock.Now()
	var out domain.BuildQueued
	for _, m := range linked {
		name := cmp.Or(m.Name, string(m.ID))
		on, known := s.on(in, m)
		if !known {
			out.Waiting = append(out.Waiting, name)
			continue
		}
		added, err := s.rebuild(ctx, domain.WarmRow{Repo: repo, Machine: m.ID, Key: on.Key(), Dir: on.Dir, Branch: head.Branch, Commit: head.Commit, HomeCommit: home.Commit, QueuedAt: now}, on, by, domain.Prepare{Asked: asked, Apply: apply})
		switch {
		case err != nil:
			return out, err
		case added:
			out.Queued = append(out.Queued, name)
		default:
			out.Busy = append(out.Busy, name)
		}
	}
	return out, nil
}

// buildPlace is the allowed repository by its spelling in the list, what the home gives it, and the machines to build
// on. It refuses a repository off the list or with no setup line, and a time with no machine online.
func (s *Service) buildPlace(ctx context.Context, repo domain.Repo) (domain.Repo, HomeRepo, []domain.Machine, error) {
	allowed, err := s.cfg.Allowed.Allowed(ctx)
	if err != nil {
		return repo, HomeRepo{}, nil, fmt.Errorf("allowed repositories: %w", err)
	}
	i := slices.IndexFunc(allowed, func(r domain.Repo) bool { return repoKey(r) == repoKey(repo) })
	if i < 0 {
		return repo, HomeRepo{}, nil, domain.ErrNotAllowed
	}
	repo = allowed[i]
	home, err := s.newestHome(ctx, repo)
	if err != nil {
		return repo, HomeRepo{}, nil, err
	}
	if s.nothingToRun(home) {
		return repo, home, nil, domain.ErrNoSetupLine
	}
	if s.cfg.Machines == nil {
		return repo, home, nil, domain.ErrNoMachineAlive
	}
	linked, err := s.linkedMachines(ctx)
	if err == nil && len(linked) == 0 {
		err = domain.ErrNoMachineAlive
	}
	return repo, home, linked, err
}

// rebuild queues w under a rebuild key unless its key is already queued or building on the machine.
func (s *Service) rebuild(ctx context.Context, w domain.WarmRow, in domain.WarmInputs, by domain.Person, asked domain.Prepare) (bool, error) {
	if s.prepares {
		w.Key, w.Box = domain.RebuildKey(w.Key, w.QueuedAt), in.Box
		if free, err := s.free(ctx, w); err != nil || !free {
			return false, err
		}
		return s.prepare(ctx, w, in.Setup, by, asked, s.cfg.Store.QueueWarm)
	}
	rows, err := s.cfg.Store.WarmStates(ctx, w.Repo, w.Machine)
	if err != nil {
		return false, fmt.Errorf("warm states of %s on %s: %w", w.Repo, w.Machine, err)
	}
	if slices.ContainsFunc(rows, func(r domain.WarmRow) bool {
		return (r.Phase == domain.WarmQueued || r.Phase == domain.WarmBuilding) && domain.BaseKey(r.Key) == w.Key
	}) {
		return false, nil
	}
	w.Key = domain.RebuildKey(w.Key, w.QueuedAt)
	added, err := s.cfg.Store.QueueWarm(ctx, w)
	if added {
		s.cfg.Log.Info("warm rebuild queued", "repo", w.Repo, "machine", w.Machine, "key", w.Key[:12], "commit", w.Commit.Short())
	}
	return added, err //nolint:wrapcheck // the store names the build
}
