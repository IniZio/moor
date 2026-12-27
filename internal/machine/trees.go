package machine

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// Treeable tells whether t gets a tree of a repository, host/owner/name: one its Box proxy fetches with its forge
// credentials, or the run repository when the forge serves it with no credentials. A start, a forge clone and the line
// that names forge_clone after an Apply all ask.
func (c *Control) Treeable(ctx context.Context, t domain.Task) (func(repo string) bool, error) {
	var readable []domain.Repo
	if c.cfg.Readable != nil {
		var err error
		if readable, err = c.cfg.Readable(ctx, t); err != nil {
			return nil, fmt.Errorf("the repositories task %s can read: %w", t.ID, err)
		}
	}
	return func(repo string) bool {
		if slices.ContainsFunc(readable, func(x domain.Repo) bool { return x.String() == repo }) {
			return true
		}
		return repo == t.Repo.String() && !t.OwnsNoRepo(c.cfg.Home) && c.public(ctx, t.Repo)
	}, nil
}

// public tells whether the forge serves repo to a fetch with no credentials. The portal asks the forge itself, not
// through the task's proxy, so a private answer reports no refusal on the task. A failed ask gives no tree.
func (c *Control) public(ctx context.Context, repo domain.Repo) bool {
	if c.cfg.Public == nil {
		return false
	}
	ok, err := c.cfg.Public(ctx, repo)
	if err != nil {
		c.cfg.Log.Warn("the forge was not asked whether it serves the run repository with no token", "repo", repo, "err", err)
	}
	return ok && err == nil
}
