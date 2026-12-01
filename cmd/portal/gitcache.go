package main

import (
	"errors"
	"flag"
	"log/slog"
	"strconv"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/gitcache"
)

// gitCacheFlags are the text of the limits the portal tidies machines' git mirrors by, read once flags are parsed.
type gitCacheFlags struct{ unused, budgetGiB string }

func (g *gitCacheFlags) bind(fs *flag.FlagSet, getenv func(string) string) {
	def := domain.DefaultGitCacheLimits()
	fs.StringVar(&g.unused, "git-cache-unused", orDefault(getenv("PORTAL_GIT_CACHE_UNUSED"), def.UnusedFor.String()),
		"how long a machine keeps a repository's git mirror no task used, such as 720h; 0 keeps it (PORTAL_GIT_CACHE_UNUSED)")
	fs.StringVar(&g.budgetGiB, "git-cache-budget-gib", orDefault(getenv("PORTAL_GIT_CACHE_BUDGET_GIB"), strconv.FormatInt(def.Budget>>30, 10)),
		"GiB of git mirrors a machine keeps before the least recently used go; 0 sets no budget (PORTAL_GIT_CACHE_BUDGET_GIB)")
}

func (g gitCacheFlags) limits() (domain.GitCacheLimits, error) {
	lim := domain.DefaultGitCacheLimits()
	unused, err := time.ParseDuration(g.unused)
	if err != nil || unused < 0 {
		return lim, errors.New("git-cache-unused must be a duration, such as 720h, or 0")
	}
	budget, err := strconv.ParseInt(g.budgetGiB, 10, 64)
	if err != nil || budget < 0 || budget > 1<<30 {
		return lim, errors.New("git-cache-budget-gib must be a whole number of GiB, or 0")
	}
	lim.UnusedFor, lim.Budget = unused, budget<<30
	return lim, nil
}

func newGitCache(cfg config, db *store.Store, allowed gitcache.Allowed) *gitcache.Service {
	return gitcache.New(gitcache.Config{Store: db, Allowed: allowed, Clock: systemClock{}, Limits: cfg.gitCache, Log: slog.Default()})
}
