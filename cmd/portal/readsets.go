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
// commit. A forge it cannot reach is a refusal that says so: no set is guessed.
func (r *readSets) For(ctx context.Context, own domain.Repo, home domain.Commit) (domain.ReadSet, error) {
	subs, err := r.submodules(ctx, own)
	if err != nil {
		return domain.ReadSet{}, &domain.RefusedError{Reason: fmt.Sprintf("the submodules %s declares on its default branch could not be read from GitHub: %v", own.Path, err)}
	}
	var pins []domain.Repo
	if r.pins != nil {
		pins = r.pins(home)
	}
	return domain.NewReadSet(own, subs, pins), nil
}

// submodules are the repositories own's default branch declares that the App's installation covers. With no App in
// the settings nothing can read the forge, so there are none.
func (r *readSets) submodules(ctx context.Context, own domain.Repo) ([]domain.Repo, error) {
	declared, err := r.declaredBy(ctx, own)
	switch {
	case errors.Is(err, errNoApp):
		return nil, nil
	case err != nil:
		return nil, err
	case len(declared) == 0:
		return nil, nil
	}
	installed, err := r.installed(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(declared, func(d domain.Repo) bool {
		return !slices.ContainsFunc(installed, func(i domain.Repo) bool { return i.Host == d.Host && strings.EqualFold(string(i.Path), string(d.Path)) })
	}), nil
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

// admitReads refuses a task's start, with why, when its read set cannot be worked out, so a task whose Box starts later
// fails before its desk starts and its reader checks anything out.
func admitReads(reads *readSets) func(context.Context, domain.Task) error {
	return func(ctx context.Context, t domain.Task) error {
		_, err := reads.For(ctx, t.Repo, t.HomeCommit)
		var refused *domain.RefusedError
		if errors.As(err, &refused) {
			return &machine.RefusedStart{Reason: refused.Reason}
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
