package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/warm"
)

// warmForge reads a repository's default branch head through the settings' App.
type warmForge struct{ g *githubApp }

func (f warmForge) DefaultHead(ctx context.Context, repo domain.Repo) (domain.WarmHead, error) {
	if repo.Host != domain.DefaultRepoHost {
		return domain.WarmHead{}, fmt.Errorf("%s is not on GitHub", repo)
	}
	a, err := f.g.adapter(ctx)
	if err != nil {
		return domain.WarmHead{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	return a.DefaultHead(ctx, string(repo.Path), domain.DependencyFile) //nolint:wrapcheck // the adapter names the repository
}

// warmHome reads a repository's patches from the home the replica holds and its setup line from its repo spec.
type warmHome struct {
	home  skillSource
	specs func(context.Context, domain.SettingsRepo) (domain.RepoSpec, error)
	// specRepos are the repositories that have a spec, listed with the ones the home has a folder for.
	specRepos func(context.Context) ([]domain.Repo, error)
}

func (h warmHome) Repository(commit domain.Commit, repo domain.Repo) (warm.HomeRepo, error) {
	set, err := h.home.SkillsAt(context.Background(), commit)
	if err != nil {
		return warm.HomeRepo{}, err //nolint:wrapcheck // the home says it was not fetched
	}
	spec, err := h.specs(context.Background(), domain.RepoSettings(repo))
	if err != nil {
		return warm.HomeRepo{}, fmt.Errorf("the repo spec of %s: %w", repo, err)
	}
	out := warm.HomeRepo{Commit: set.Commit, Setup: spec.Setup, Skills: len(set.Pack.PlacedFor(string(repo.Host), string(repo.Path)).Repository)}
	for _, p := range set.Pack.PatchesFor(string(repo.Host), string(repo.Path)) {
		out.Patches = append(out.Patches, domain.Patch{Name: p.Name, Diff: p.Diff})
	}
	return out, nil
}

func (h warmHome) Folders() ([]domain.Repo, error) {
	set, err := h.home.SkillsAt(context.Background(), "")
	if err != nil {
		return nil, err //nolint:wrapcheck // the home says it was not fetched
	}
	var out []domain.Repo
	for _, key := range set.Pack.Repositories() {
		if host, path, ok := strings.Cut(key, "/"); ok {
			out = append(out, domain.Repo{Host: domain.RepoHost(host), Path: domain.RepoPath(path)})
		}
	}
	withSpec, err := h.specRepos(context.Background())
	if err != nil {
		return nil, fmt.Errorf("the repositories with a spec: %w", err)
	}
	for _, r := range withSpec {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out, nil
}

// pushFan tells each of its listeners of a push.
type pushFan []github.Pushes

func (f pushFan) Pushed(repo domain.Repo, branch string) {
	for _, p := range f {
		p.Pushed(repo, branch)
	}
}

// pushedTo is warms and then rest, when there is one, told of each push.
func pushedTo(warms *warm.Service, rest github.Pushes) github.Pushes {
	if rest == nil {
		return pushFan{warms}
	}
	return pushFan{warms, rest}
}

type prepareTasks struct {
	*store.Store
	tasks *task.Service
}

func (p prepareTasks) StartPrepare(ctx context.Context, s domain.PrepareStart) error {
	_, err := p.tasks.StartPrepare(ctx, s)
	return err //nolint:wrapcheck // the warm service names the repository
}

func (p prepareTasks) WithdrawPrepare(ctx context.Context, id domain.TaskID) (bool, error) {
	out, err := p.tasks.WithdrawPrepare(ctx, id)
	return err == nil && out.Task.State == domain.Cancelled, err //nolint:wrapcheck // the warm service names the task
}

// prepareOn has warms look for what is due when the home changes and when a Prepare task ends, and with Prepare tasks on
// also when a repository's settings are saved. Off, it starts none, and settles those that run.
func prepareOn(cfg config, warms *warm.Service, db *store.Store, tasks *task.Service, home homeSource, specs *repospec.Service) {
	if h, ok := home.(*homeRepo); ok {
		h.onChange(warms.Soon)
	}
	tasks.NotifyMoved(func(_ context.Context, t domain.Task, _ domain.State) { warms.TaskEnded(t) })
	if !cfg.prepareTasks {
		warms.SettleWith(prepareTasks{db, tasks})
		return
	}
	warms.PrepareWith(prepareTasks{db, tasks})
	specs.OnSaved(warms.Changed)
}

type warmDB interface {
	warm.Store
	warm.Machines
	warm.Mirrors
	LatestRepoSpec(ctx context.Context, settings domain.SettingsRepo) (domain.SettingsVersion, error)
	RepoSpecRepos(ctx context.Context) ([]domain.Repo, error)
}

func newWarm(cfg config, db warmDB, hub *githubApp, home skillSource, allowed warm.Allowed) *warm.Service {
	return warm.New(warm.Config{
		Store: db, Forge: warmForge{hub}, Home: warmHome{home, latestSpec(db), db.RepoSpecRepos}, NewestHome: newestHome(home), Allowed: allowed, Machines: db, Mirrors: db, Clock: systemClock{}, BoxImage: cfg.images.Box, Log: slog.Default(),
	})
}
