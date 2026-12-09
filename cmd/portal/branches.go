package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// branchTTL is how long a repository's default branch read from GitHub is kept, a failed read as unknown too.
const branchTTL = 10 * time.Minute

// branchCache keeps push targets' default branches, since every proxy reads its policy each second.
type branchCache struct {
	read func(context.Context, domain.Repo) (string, error)
	log  *slog.Logger
	now  func() time.Time
	mu   sync.Mutex
	kept map[domain.Repo]keptBranch
}

type keptBranch struct {
	branch string
	until  time.Time
}

func newBranchCache(read func(context.Context, domain.Repo) (string, error), log *slog.Logger) *branchCache {
	return &branchCache{read: read, log: log, now: time.Now, kept: map[domain.Repo]keptBranch{}}
}

// of is repo's default branch, empty when GitHub could not say, so the push guard refuses main and master instead.
func (c *branchCache) of(ctx context.Context, repo domain.Repo) string {
	c.mu.Lock()
	k, ok := c.kept[repo]
	c.mu.Unlock()
	if ok && c.now().Before(k.until) {
		return k.branch
	}
	branch, err := c.read(ctx, repo)
	if err != nil {
		c.log.Warn("default branch", "repo", repo, "err", err)
	}
	c.mu.Lock()
	c.kept[repo] = keptBranch{branch: branch, until: c.now().Add(branchTTL)}
	c.mu.Unlock()
	return branch
}
