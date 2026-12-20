package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// lockedSpec reads the repository spec version the task's lock names, the one its first start ran under, so a wake keeps
// what the task started with. A task that started with no spec gets the empty one.
func lockedSpec(db *store.Store) func(context.Context, domain.Task) (domain.RepoSpec, error) {
	return func(ctx context.Context, t domain.Task) (domain.RepoSpec, error) {
		if t.Lock == nil || t.Lock.RepoSpecVersion() == 0 {
			return domain.RepoSpec{}, nil
		}
		v, err := db.RepoSpecAt(ctx, t.Repo, t.Lock.RepoSpecVersion())
		if err != nil {
			return domain.RepoSpec{}, fmt.Errorf("the repo spec of task %s: %w", t.ID, err)
		}
		return parseSpec(v)
	}
}

// ownSpec reads the version of the spec a task started under, its saved spec's or its own, none for a task with none.
func ownSpec(db *store.Store) func(context.Context, domain.Task) (domain.SettingsVersion, error) {
	return func(ctx context.Context, t domain.Task) (domain.SettingsVersion, error) {
		if t.SpecVersion == 0 {
			return domain.SettingsVersion{}, nil
		}
		return db.TaskSpecAt(ctx, domain.SpecFileOf(t), t.SpecVersion)
	}
}

// taskSpecOf reads the spec version the task holds, the zero spec for a task with no stored spec.
func taskSpecOf(db *store.Store) func(context.Context, domain.Task) (domain.TaskSpec, error) {
	return func(ctx context.Context, t domain.Task) (domain.TaskSpec, error) {
		v, err := ownSpec(db)(ctx, t)
		if err != nil || v.Text == "" {
			return domain.TaskSpec{}, err
		}
		spec, err := yamlfile.ParseOwnSpec([]byte(v.Text))
		if err != nil {
			return domain.TaskSpec{}, fmt.Errorf("the spec of task %s: %w", t.ID, err)
		}
		return domain.TaskSpec(spec), nil
	}
}

// grantedHosts are the hosts the task's spec grants at the version the task holds, none for a task with no stored spec.
// Applying a change to a running task's own spec moves that version, so the next policy read takes its hosts.
func grantedHosts(ctx context.Context, db *store.Store, t domain.Task) ([]domain.HostAllow, error) {
	if t.DraftOf != "" {
		return draftHosts(ctx, db, t)
	}
	spec, err := taskSpecOf(db)(ctx, t)
	return spec.Hosts, err
}

// draftHosts are the hosts of the saved version a draft's Try runs against when the draft grants what that version
// grants, so a change to the prompt alone is measured with the network the spec has. Unsaved text grants no host.
func draftHosts(ctx context.Context, db *store.Store, t domain.Task) ([]domain.HostAllow, error) {
	change, err := db.TryChangeOf(ctx, t.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	c, ok := change.(domain.SpecVersions)
	if err != nil || !ok || c.Text == "" {
		return nil, err //nolint:wrapcheck // the store names the task
	}
	draft, err := yamlfile.ParseOwnSpec([]byte(c.Text))
	if err != nil {
		return nil, fmt.Errorf("the draft of task %s: %w", t.ID, err)
	}
	base, err := taskSpecOf(db)(ctx, domain.Task{ID: t.ID, Spec: t.Spec, SpecVersion: c.Base})
	if err != nil || !base.SamePermissions(domain.TaskSpec(draft)) {
		return nil, err
	}
	return base.Hosts, nil
}

// resultWords are the result words of the spec version the task holds, so a word applied to a running task's spec is
// one its next publish may use. A task with no stored spec, or a spec that lists none, takes the defaults.
func resultWords(db *store.Store) func(context.Context, domain.Task) (domain.ResultWords, error) {
	return func(ctx context.Context, t domain.Task) (domain.ResultWords, error) {
		spec, err := taskSpecOf(db)(ctx, t)
		return spec.Results, err
	}
}

type latestRepoSpecs interface {
	LatestRepoSpec(ctx context.Context, repo domain.Repo) (domain.SettingsVersion, error)
}

// latestSpec reads the newest spec of a repository, the empty one when it has none.
func latestSpec(db latestRepoSpecs) func(context.Context, domain.Repo) (domain.RepoSpec, error) {
	return func(ctx context.Context, repo domain.Repo) (domain.RepoSpec, error) {
		v, err := db.LatestRepoSpec(ctx, repo)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.RepoSpec{}, nil
		}
		if err != nil {
			return domain.RepoSpec{}, err //nolint:wrapcheck // the store names the repository
		}
		return parseSpec(v)
	}
}

func parseSpec(v domain.SettingsVersion) (domain.RepoSpec, error) {
	spec, _, err := yamlfile.ReadRepoSpec([]byte(v.Text))
	if err != nil {
		return domain.RepoSpec{}, fmt.Errorf("repo spec v%d: %w", v.N, err)
	}
	return spec, nil
}

// specEtcHosts is the names the task's locked spec gives its Box.
func specEtcHosts(spec func(context.Context, domain.Task) (domain.RepoSpec, error)) func(context.Context, domain.Task) ([]domain.EtcHost, error) {
	return func(ctx context.Context, t domain.Task) ([]domain.EtcHost, error) {
		s, err := spec(ctx, t)
		return s.EtcHosts, err
	}
}
