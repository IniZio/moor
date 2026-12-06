package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

// taskLocks keeps each task's lock, with the default-branch head of each granted repository other than the one the
// run was started on, whose checkout the runner reports.
func taskLocks(db *store.Store, home skillSource, heads func(context.Context, domain.Repo) (domain.WarmHead, error)) func(context.Context, domain.Task, domain.Lock) (*domain.Lock, error) {
	return func(ctx context.Context, t domain.Task, l domain.Lock) (*domain.Lock, error) {
		set, err := home.SkillsAt(ctx, t.HomeCommit)
		var gone *unreachableHome
		if errors.As(err, &gone) {
			return nil, &machine.RefusedStart{Reason: gone.Error()}
		}
		if err != nil {
			return nil, fmt.Errorf("lock of task %s: %w", t.ID, err)
		}
		l.Home, l.Skills = set.Commit, set.Pins
		if l.Home == "" {
			l.Unknown["home"] = "this portal reads no team home from a repository"
		}
		fillHeads(ctx, t, &l, heads)
		hosts, err := grantedHosts(ctx, db, t)
		if err != nil {
			return nil, fmt.Errorf("lock of task %s: %w", t.ID, err)
		}
		for _, h := range hosts {
			l.Hosts = append(l.Hosts, h.String())
		}
		return db.KeepLock(ctx, t.ID, l)
	}
}

// fillHeads sets the commit of each repository in l other than the one t was started on and granted read to its
// default-branch head, or names in l.Unknown why that head is not read.
func fillHeads(ctx context.Context, t domain.Task, l *domain.Lock, heads func(context.Context, domain.Repo) (domain.WarmHead, error)) {
	for i, r := range l.Repos {
		at := slices.IndexFunc(t.Repos, func(g domain.TaskRepo) bool { return g.Repo.String() == r.Repo })
		if r.Commit != "" || r.Repo == t.Repo.String() || at < 0 {
			continue
		}
		if domain.ScopeOf(t.Repos[at].Actions).Contents == "" {
			l.Unknown[domain.CommitKey(r.Repo)] = "this task was granted no read of it, so moor reads no head"
			continue
		}
		h, err := heads(ctx, t.Repos[at].Repo)
		if err != nil {
			l.Unknown[domain.CommitKey(r.Repo)] = "its default branch head could not be read: " + err.Error()
			continue
		}
		l.Repos[i].Commit = domain.Commit(h.Commit)
	}
}
