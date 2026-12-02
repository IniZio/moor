package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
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

// warmHome reads a repository's setup line and patches from the home the replica holds.
type warmHome struct{ home skillSource }

func (h warmHome) Repository(commit domain.Commit, repo domain.Repo) (warm.HomeRepo, error) {
	set, err := h.home.SkillsAt(context.Background(), commit)
	if err != nil {
		return warm.HomeRepo{}, err //nolint:wrapcheck // the home says it was not fetched
	}
	out := warm.HomeRepo{Commit: set.Commit, Setup: set.Pack.SetupFor(string(repo.Host), string(repo.Path)), Skills: len(set.Pack.PlacedFor(string(repo.Host), string(repo.Path)).Repository)}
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
	return out, nil
}

// pushFan tells each of its listeners of a push.
type pushFan []github.Pushes

func (f pushFan) Pushed(repo domain.Repo, branch string) {
	for _, p := range f {
		p.Pushed(repo, branch)
	}
}

type warmDB interface {
	warm.Store
	warm.Machines
	warm.Mirrors
}

func newWarm(cfg config, db warmDB, hub *githubApp, home skillSource, allowed warm.Allowed) *warm.Service {
	return warm.New(warm.Config{
		Store: db, Forge: warmForge{hub}, Home: warmHome{home}, Allowed: allowed, Machines: db, Mirrors: db, Clock: systemClock{}, BoxImage: cfg.images.Box, Log: slog.Default(),
	})
}
