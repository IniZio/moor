package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

func (a asks) proposeRepoSpec(ctx context.Context, t domain.Task, in domain.Ask) (domain.Ask, error) {
	if a.repoSpecs == nil {
		return domain.Ask{}, fmt.Errorf("%w: this portal keeps no repository settings", domain.ErrRefused)
	}
	if _, ok := t.SettingsRepo(a.homeRepo).Repo(); !ok {
		return domain.Ask{}, fmt.Errorf("%w: %s", domain.ErrRefused, domain.NoRepoSpecHere)
	}
	cur, err := a.repoSpecBase(ctx, t)
	if err != nil {
		return domain.Ask{}, err
	}
	return a.proposeOver(ctx, t, cur.N, in, func() (*domain.SpecChange, error) {
		return checkedChange(ctx, "", cur, in, a.checkedRepoSpec)
	})
}

// proposeOver keys in over n, so the same call after the document moved on is a new ask.
func (a asks) proposeOver(ctx context.Context, t domain.Task, n int, in domain.Ask, change func() (*domain.SpecChange, error)) (domain.Ask, error) {
	in.Key = keyOver(in.Key, n)
	known, err := a.opening(ctx, t, &in, func(domain.Task) (domain.KeptProposal, error) {
		c, err := change()
		return domain.KeptProposal{Spec: c}, err
	})
	if err != nil || known != nil {
		return deref(known), err
	}
	c, err := change()
	if err != nil {
		return domain.Ask{}, err
	}
	in.Task = t.ID
	in.Spec, in.SpecEdits = c, nil
	return a.raise(ctx, a.expiring(t, in))
}

func (a asks) repoSpecBase(ctx context.Context, t domain.Task) (domain.SettingsVersion, error) {
	if t.Measured() {
		return a.armRepoSpec(ctx, t)
	}
	return a.newestRepoSpec(ctx, t)
}

// newestRepoSpec is the newest version of t's settings repository's spec, and a refusal for a task that has none.
func (a asks) newestRepoSpec(ctx context.Context, t domain.Task) (domain.SettingsVersion, error) {
	repo, ok := t.SettingsRepo(a.homeRepo).Repo()
	if !ok {
		return domain.SettingsVersion{}, fmt.Errorf("%w: %s", domain.ErrRefused, domain.NoRepoSpecHere)
	}
	return a.repoSpecs.Current(ctx, repo) //nolint:wrapcheck // the service names the spec
}

func (a asks) taskSpecBase(ctx context.Context, t domain.Task) (domain.StoredSpec, error) {
	switch {
	case t.Measured() && t.DraftOf != "":
		return a.draftSpec(ctx, t)
	case t.Measured():
		return a.armTaskSpec(ctx, t)
	}
	return a.taskSpecOf(ctx, t)
}

func (a asks) takesProposalOf(ctx context.Context, t domain.Task, cur domain.StoredSpec) error {
	if t.Measured() && t.DraftOf != "" {
		return a.keepsOpen(ctx, t, cur.File)
	}
	return a.takesProposal(ctx, t, cur)
}
