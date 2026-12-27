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

// publicFresh is how long GitHub's answer that a repository is public or private is taken as read. GitHub allows a
// caller with no token 60 reads an hour: with maxPublicChecks a repository asks at most 10 x 2 = 20 an hour per replica.
const publicFresh = 30 * time.Minute

// maxPublicChecks is the most submodules of one repository the App does not cover that a start asks GitHub about, so one
// .gitmodules cannot spend the hour's reads with no token.
const maxPublicChecks = 10

// forge reads a repository's default branch head and a file at a commit, as the settings' App, and tells whether it
// serves a repository with no token.
type forge interface {
	DefaultCommit(ctx context.Context, repo domain.Repo) (domain.Commit, error)
	FileAt(ctx context.Context, repo domain.Repo, commit domain.Commit, path string) ([]byte, error)
	Public(ctx context.Context, repo domain.Repo) (bool, error)
}

// readSets works out what a task may read when its policy is served. The submodules come from .gitmodules at the
// head of the own repository's default branch, never the task's commit, since a pull request controls its own file.
type readSets struct {
	forge     forge
	installed func(context.Context) ([]domain.Repo, error)
	pins      func(home domain.Commit) []domain.Repo
	// specReads are the repositories the repo spec of a settings repository reads; nil reads none.
	specReads func(ctx context.Context, settings domain.SettingsRepo) ([]domain.Repo, error)
	now       func() time.Time

	mu    sync.Mutex
	heads map[domain.Repo]seenHead
	// declared holds the repositories .gitmodules names, per repository and default branch commit.
	declared map[repoAt][]domain.Repo
	// public holds GitHub's answer whether a repository is served with no token, and when it was read.
	public map[domain.Repo]seenPublic
}

type seenPublic struct {
	public bool
	at     time.Time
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
	return &readSets{forge: f, installed: installed, pins: pins, now: time.Now, heads: map[domain.Repo]seenHead{}, declared: map[repoAt][]domain.Repo{}, public: map[domain.Repo]seenPublic{}}
}

// For is the read set of the repository whose settings are given, for a reader that holds no task, such as a warm
// build, with no home commit. A reader that holds a task asks ofTask. A forge it cannot reach is a refusal that says so: no set is guessed. A repository the repo spec reads joins
// only when the App's installation covers it; admitReads refuses a start while one is not.
func (r *readSets) For(ctx context.Context, settings domain.SettingsRepo, home domain.Commit) (domain.ReadSet, error) {
	own, _ := settings.Repo()
	s, _, err := r.withUncovered(ctx, own, settings, home)
	return s, err
}

// ofTask is the read set of t: For, with the read list of t's settings repository. A task with no repository of its own
// reads no read list, and none of the submodules of the repository it was born on.
func (r *readSets) ofTask(ctx context.Context, t domain.Task) (domain.ReadSet, error) {
	s, _, err := r.withUncovered(ctx, t.Repo, t.SettingsRepo(), t.HomeCommit)
	return s, err
}

// listed are the repositories Settings lists, the ones the App is installed on. With no list there are none.
func (r *readSets) listed(ctx context.Context) ([]domain.Repo, error) {
	if r.installed == nil {
		return nil, nil
	}
	return r.installed(ctx)
}

// uncovered are the repositories a task would read that the App's installation does not cover: the submodules its
// default branch declares, and the repositories its repo spec reads.
type uncovered struct{ submodules, reads []domain.Repo }

// withUncovered is For and the repositories it left out because the App's installation does not cover them. With no
// settings repository the set is own and the pins alone.
func (r *readSets) withUncovered(ctx context.Context, own domain.Repo, settings domain.SettingsRepo, home domain.Commit) (domain.ReadSet, uncovered, error) {
	var pins []domain.Repo
	if r.pins != nil {
		pins = r.pins(home)
	}
	if _, ok := settings.Repo(); !ok {
		return domain.NewReadSet(own, nil, pins), uncovered{}, nil
	}
	subs, notSubs, left, err := r.submodules(ctx, own)
	if refused := (*domain.RefusedError)(nil); errors.As(err, &refused) {
		return domain.ReadSet{}, uncovered{}, refused
	}
	if err != nil {
		return domain.ReadSet{}, uncovered{}, &domain.RefusedError{Reason: fmt.Sprintf("the submodules %s declares on its default branch could not be read from GitHub: %v", own.Path, err)}
	}
	s := domain.NewReadSet(own, subs, pins)
	s.LeftOut = left
	if r.specReads == nil {
		return s, uncovered{submodules: notSubs}, nil
	}
	reads, err := r.specReads(ctx, settings)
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

// submodules are the repositories own's default branch declares, split into those the App's installation covers, the
// private ones it does not, and the public ones it does not, which the read set leaves out: no token reaches them, the
// proxy refuses their fetch, and the checkout leaves them empty. With no App in the settings nothing can read the forge,
// so there are none of any. Past maxPublicChecks uncovered ones it asks GitHub nothing and gives an error that counts them.
func (r *readSets) submodules(ctx context.Context, own domain.Repo) (in, out, left []domain.Repo, err error) {
	declared, err := r.declaredBy(ctx, own)
	switch {
	case errors.Is(err, errNoApp):
		return nil, nil, nil, nil
	case err != nil:
		return nil, nil, nil, err
	case len(declared) == 0:
		return nil, nil, nil, nil
	}
	installed, err := r.installed(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	in, others := splitInstalled(declared, installed)
	if len(others) > maxPublicChecks {
		return nil, nil, nil, &domain.RefusedError{Reason: fmt.Sprintf("%s names %d submodules outside the GitHub App, and moor's limit is %d", own.Path, len(others), maxPublicChecks)}
	}
	for _, d := range others {
		public, err := r.isPublic(ctx, d)
		switch {
		case err != nil:
			return nil, nil, nil, err
		case public:
			left = append(left, d)
		default:
			out = append(out, d)
		}
	}
	return in, out, left, nil
}

// splitInstalled splits declared into the repositories installed names and the rest.
func splitInstalled(declared, installed []domain.Repo) (in, others []domain.Repo) {
	for _, d := range declared {
		if slices.ContainsFunc(installed, func(i domain.Repo) bool { return i.Host == d.Host && strings.EqualFold(string(i.Path), string(d.Path)) }) {
			in = append(in, d)
		} else {
			others = append(others, d)
		}
	}
	return in, others
}

// isPublic tells whether GitHub serves repo with no token, as it said within publicFresh. A failed ask is an error,
// never a private answer, so a GitHub that cannot be read is not reported as an App that is not installed.
func (r *readSets) isPublic(ctx context.Context, repo domain.Repo) (bool, error) {
	r.mu.Lock()
	seen, ok := r.public[repo]
	r.mu.Unlock()
	if ok && r.now().Sub(seen.at) < publicFresh {
		return seen.public, nil
	}
	public, err := r.forge.Public(ctx, repo)
	if err != nil {
		return false, fmt.Errorf("ask whether %s is public: %w", repo.Path, err)
	}
	r.mu.Lock()
	r.public[repo] = seenPublic{public: public, at: r.now()}
	r.mu.Unlock()
	return public, nil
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

// readsRefusal is why a task on own cannot start, empty when it can: its read set cannot be worked out, a submodule its
// default branch declares is on a repository the App's installation does not cover, or its repo spec reads one. The
// checkout clones every submodule, so such a task would fail there, with advice no permissions line can act on. It
// depends on the repository alone, so the start and the making of a task decide it here and nowhere else. unread says
// the reason is that GitHub could not be read, which asking again may mend.
func readsRefusal(ctx context.Context, reads *readSets, own domain.Repo, settings domain.SettingsRepo, home domain.Commit) (reason string, unread bool) {
	_, notCovered, err := reads.withUncovered(ctx, own, settings, home)
	var refused *domain.RefusedError
	switch {
	case errors.As(err, &refused):
		return refused.Reason, true
	case err == nil && len(notCovered.submodules) > 0:
		return domain.SubmodulesNotInstalled(own, notCovered.submodules), false
	case err == nil && len(notCovered.reads) > 0:
		return domain.NotReadable(string(notCovered.reads[0].Path)) + ": the repo spec reads it, but the forge app is not installed on it", false
	}
	return "", false
}

// admitReads refuses a task's start, with why, as readsRefusal says.
func admitReads(reads *readSets) func(context.Context, domain.Task) error {
	return func(ctx context.Context, t domain.Task) error {
		if reason, _ := readsRefusal(ctx, reads, t.Repo, t.SettingsRepo(), t.HomeCommit); reason != "" {
			return &machine.RefusedStart{Reason: reason}
		}
		return nil
	}
}

// makingBound is how long making a task waits on GitHub for readsRefusal. The default branch head and its .gitmodules
// take one call each, and the installations and the repo spec none, since both are kept; a task made in this long
// would have waited that long in the queue for the same answer.
const makingBound = 3 * time.Second

// admitMaking refuses a task, when it is made, for what admitReads would refuse its start for, with the same sentence
// and before the task is queued. A GitHub that fails or answers past bound refuses nothing: the task is made, and its
// start decides, as before. A person's task and an event's both ask it, so none waits in the queue to fail.
func admitMaking(reads *readSets, bound time.Duration) func(context.Context, domain.Repo) error {
	return func(ctx context.Context, repo domain.Repo) error {
		ctx, cancel := context.WithTimeout(ctx, bound)
		defer cancel()
		if reason, unread := readsRefusal(ctx, reads, repo, domain.RepoSettings(repo), ""); reason != "" && !unread {
			return &domain.StartRefusedError{Reason: reason}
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
