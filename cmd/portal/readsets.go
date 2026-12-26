package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

// headFresh is how long a default branch's head is taken as read, so a proxy's policy reads each second ask the forge
// at most once a minute.
const headFresh = time.Minute

// gitModulesFile is the file whose urls name a repository's submodules.
const gitModulesFile = ".gitmodules"

// forge reads a repository's default branch head and a file at a commit, as the settings' App.
type forge interface {
	DefaultCommit(ctx context.Context, repo domain.Repo) (domain.Commit, error)
	FileAt(ctx context.Context, repo domain.Repo, commit domain.Commit, path string) ([]byte, error)
}

// readSets works out what a task may read when its policy is served. The submodules come from .gitmodules at the
// head of the own repository's default branch, never the task's commit, since a pull request controls its own file.
type readSets struct {
	forge     forge
	installed func(context.Context) ([]domain.Repo, error)
	pins      func(home domain.Commit) []domain.Repo
	// specReads are the repositories the repo spec of the own repository reads; nil reads none.
	specReads func(ctx context.Context, own domain.Repo) ([]domain.Repo, error)
	now       func() time.Time

	mu    sync.Mutex
	heads map[domain.Repo]seenHead
	// declared holds the repositories .gitmodules names, per repository and default branch commit.
	declared map[repoAt][]domain.Repo
}

type seenHead struct {
	commit domain.Commit
	at     time.Time
}

type repoAt struct {
	repo   domain.Repo
	commit domain.Commit
}

func newReadSets(f forge, installed func(context.Context) ([]domain.Repo, error), pins func(domain.Commit) []domain.Repo) *readSets {
	return &readSets{forge: f, installed: installed, pins: pins, now: time.Now, heads: map[domain.Repo]seenHead{}, declared: map[repoAt][]domain.Repo{}}
}

// For is the read set of a task on own that started from the home commit home, or a warm build of own with no home
// commit. A forge it cannot reach is a refusal that says so: no set is guessed. A repository the repo spec reads joins
// only when the App's installation covers it; admitReads refuses a start while one is not.
func (r *readSets) For(ctx context.Context, own domain.Repo, home domain.Commit) (domain.ReadSet, error) {
	s, _, err := r.withUncovered(ctx, own, home)
	return s, err
}

// uncovered are the repositories a task would read that the App's installation does not cover: the submodules its
// default branch declares, and the repositories its repo spec reads.
type uncovered struct{ submodules, reads []domain.Repo }

// withUncovered is For and the repositories it left out because the App's installation does not cover them.
func (r *readSets) withUncovered(ctx context.Context, own domain.Repo, home domain.Commit) (domain.ReadSet, uncovered, error) {
	subs, notSubs, err := r.submodules(ctx, own)
	if err != nil {
		return domain.ReadSet{}, uncovered{}, &domain.RefusedError{Reason: fmt.Sprintf("the submodules %s declares on its default branch could not be read from GitHub: %v", own.Path, err)}
	}
	var pins []domain.Repo
	if r.pins != nil {
		pins = r.pins(home)
	}
	s := domain.NewReadSet(own, subs, pins)
	if r.specReads == nil {
		return s, uncovered{submodules: notSubs}, nil
	}
	reads, err := r.specReads(ctx, own)
	if err != nil {
		return domain.ReadSet{}, uncovered{}, fmt.Errorf("the repositories the repo spec of %s reads: %w", own.Key(), err)
	}
	covered, notReads, err := r.covered(ctx, own, reads)
	if err != nil {
		return domain.ReadSet{}, uncovered{}, &domain.RefusedError{Reason: fmt.Sprintf("the repositories the repo spec of %s reads could not be checked on GitHub: %v", own.Path, err)}
	}
	return s.WithSpecReads(covered), uncovered{submodules: notSubs, reads: notReads}, nil
}

// covered splits reads into those on own's forge that the App's installation covers and the rest.
func (r *readSets) covered(ctx context.Context, own domain.Repo, reads []domain.Repo) (in, out []domain.Repo, err error) {
	if len(reads) == 0 {
		return nil, nil, nil
	}
	installed, err := r.installed(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, d := range reads {
		if d.Host == own.Host && slices.ContainsFunc(installed, func(i domain.Repo) bool { return i.Host == d.Host && strings.EqualFold(string(i.Path), string(d.Path)) }) {
			in = append(in, d)
		} else {
			out = append(out, d)
		}
	}
	return in, out, nil
}

// submodules are the repositories own's default branch declares, split into those the App's installation covers and
// those it does not. With no App in the settings nothing can read the forge, so there are none of either.
func (r *readSets) submodules(ctx context.Context, own domain.Repo) (in, out []domain.Repo, err error) {
	declared, err := r.declaredBy(ctx, own)
	switch {
	case errors.Is(err, errNoApp):
		return nil, nil, nil
	case err != nil:
		return nil, nil, err
	case len(declared) == 0:
		return nil, nil, nil
	}
	installed, err := r.installed(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, d := range declared {
		if slices.ContainsFunc(installed, func(i domain.Repo) bool { return i.Host == d.Host && strings.EqualFold(string(i.Path), string(d.Path)) }) {
			in = append(in, d)
		} else {
			out = append(out, d)
		}
	}
	return in, out, nil
}

func (r *readSets) declaredBy(ctx context.Context, own domain.Repo) ([]domain.Repo, error) {
	commit, err := r.head(ctx, own)
	if err != nil || commit == "" {
		return nil, err
	}
	key := repoAt{own, commit}
	r.mu.Lock()
	got, ok := r.declared[key]
	r.mu.Unlock()
	if ok {
		return slices.Clone(got), nil
	}
	file, err := r.forge.FileAt(ctx, own, commit, gitModulesFile)
	if err != nil {
		return nil, fmt.Errorf("read %s at %s: %w", gitModulesFile, commit.Short(), err)
	}
	got = domain.GitModuleRepos(file, own)
	r.mu.Lock()
	r.declared[key] = got
	r.mu.Unlock()
	return slices.Clone(got), nil
}

func (r *readSets) head(ctx context.Context, own domain.Repo) (domain.Commit, error) {
	r.mu.Lock()
	seen, ok := r.heads[own]
	r.mu.Unlock()
	if ok && r.now().Sub(seen.at) < headFresh {
		return seen.commit, nil
	}
	commit, err := r.forge.DefaultCommit(ctx, own)
	if err != nil {
		return "", fmt.Errorf("read the default branch head: %w", err)
	}
	r.mu.Lock()
	r.heads[own] = seenHead{commit: commit, at: r.now()}
	r.mu.Unlock()
	return commit, nil
}

// readsFirst refuses a task's start, with why, when its read set cannot be worked out, before next gives its setup line.
func readsFirst(reads *readSets, next func(context.Context, domain.Task) (string, error)) func(context.Context, domain.Task) (string, error) {
	admit := admitReads(reads)
	return func(ctx context.Context, t domain.Task) (string, error) {
		if err := admit(ctx, t); err != nil {
			return "", err
		}
		return next(ctx, t)
	}
}

// admitReads refuses a task's start, with why, when its read set cannot be worked out, when a submodule its default
// branch declares is on a repository the App's installation does not cover, or when its repo spec reads one. The
// checkout clones every submodule, so such a task would fail there, with advice no permissions line can act on.
func admitReads(reads *readSets) func(context.Context, domain.Task) error {
	return func(ctx context.Context, t domain.Task) error {
		_, notCovered, err := reads.withUncovered(ctx, t.Repo, t.HomeCommit)
		var refused *domain.RefusedError
		switch {
		case errors.As(err, &refused):
			return &machine.RefusedStart{Reason: refused.Reason}
		case err == nil && len(notCovered.submodules) > 0:
			return &machine.RefusedStart{Reason: domain.SubmodulesNotInstalled(t.Repo, notCovered.submodules)}
		case err == nil && len(notCovered.reads) > 0:
			return &machine.RefusedStart{Reason: domain.NotReadable(string(notCovered.reads[0].Path)) + ": the repo spec reads it, but the forge app is not installed on it"}
		}
		return nil
	}
}

// admitStart refuses a start with no Box as a Box start is refused, so an unplaced pin fails it before its agent runs.
func admitStart(reads *readSets, home skillSource) func(context.Context, domain.Task) error {
	admit := admitReads(reads)
	return func(ctx context.Context, t domain.Task) error {
		if err := admit(ctx, t); err != nil {
			return err
		}
		return pinsPlaced(ctx, home, t)
	}
}

// pinnedRepos are the repositories the lock file of the home commit pins, or of the newest one held.
func (h *homeRepo) pinnedRepos(commit domain.Commit) []domain.Repo {
	h.mu.Lock()
	var lock []byte
	for i, k := range h.kept {
		if i == 0 || k.commit == commit {
			lock = k.home.Lock
		}
	}
	h.mu.Unlock()
	if lock == nil {
		return nil
	}
	entries, _ := yamlfile.SkillsLock(lock)
	out := make([]domain.Repo, len(entries))
	for i, e := range entries {
		out[i] = e.Repo
	}
	return out
}
