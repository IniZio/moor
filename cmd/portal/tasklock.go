package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

// taskLocks keeps each task's lock, with the default-branch head of each granted repository other than the one the
// run was started on, whose checkout the runner reports.
func taskLocks(db *store.Store, home skillSource, heads func(context.Context, domain.Repo) (domain.WarmHead, error)) func(context.Context, domain.Task, domain.Lock) (*domain.Lock, error) {
	return func(ctx context.Context, t domain.Task, l domain.Lock) (*domain.Lock, error) {
		set, err := lockHome(ctx, home, t, &l)
		var gone *unreachableHome
		if errors.As(err, &gone) {
			return nil, &machine.RefusedStart{Reason: gone.Error()}
		}
		if err != nil {
			return nil, fmt.Errorf("lock of task %s: %w", t.ID, err)
		}
		l.Home, l.Skills = set.Commit, set.Pins
		if l.Home == "" {
			l.Unknown["home"] = "this portal reads no organisation home from a repository"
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

// lockHome gives the skills of the home the task is locked to: the commit it was created at, or else the newest.
func lockHome(ctx context.Context, home skillSource, t domain.Task, l *domain.Lock) (skillSet, error) {
	commit, newest := t.HomeCommit, newestHome(home)
	if commit == "" && newest != nil {
		var err error
		if commit, err = newest(ctx); err != nil {
			slog.WarnContext(ctx, "newest home commit not read", "task", t.ID, "err", err)
			l.Unknown["home"] = "its newest commit could not be read, so this is the last one fetched: " + gitHubWords(err)
		}
	}
	return home.SkillsAt(ctx, commit) //nolint:wrapcheck // taskLocks names the task
}

// gitHubWords is what a failed call to GitHub reads as on a page or a stored row: moor's own words for a refusal, else
// the status GitHub answered or that moor could not reach it, never the URL, address or git text of the fault.
func gitHubWords(err error) string {
	if words, ok := conversation.OwnWords(err); ok {
		return words
	}
	return github.Unreached(err)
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
			l.Unknown[domain.CommitKey(r.Repo)] = "its default branch head could not be read: " +
				conversation.Words(ctx, err, "moor could not reach the repository", "default branch head not read", "task", t.ID, "repo", r.Repo)
			continue
		}
		l.Repos[i].Commit = domain.Commit(h.Commit)
	}
}
