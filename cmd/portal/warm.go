package main

import (
	"context"
	"fmt"
	"log/slog"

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
	set, err := h.home.SkillsAt(commit)
	if err != nil {
		return warm.HomeRepo{}, err //nolint:wrapcheck // the home says it was not fetched
	}
	out := warm.HomeRepo{Commit: set.Commit, Setup: set.Pack.SetupFor(string(repo.Host), string(repo.Path))}
	for _, p := range set.Pack.PatchesFor(string(repo.Host), string(repo.Path)) {
		out.Patches = append(out.Patches, domain.Patch{Name: p.Name, Diff: p.Diff})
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

// warmDB is what the warm service reads from the database: its rows, and the machines.
type warmDB interface {
	warm.Store
	warm.Machines
}

func newWarm(cfg config, db warmDB, hub *githubApp, home skillSource, allowed warm.Allowed) *warm.Service {
	return warm.New(warm.Config{
		Store: db, Forge: warmForge{hub}, Home: warmHome{home}, Allowed: allowed, Machines: db, Clock: systemClock{}, BoxImage: cfg.images.Box, Log: slog.Default(),
	})
}
