package main

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheGitCacheLimitsDefaultToTheDomainsAndTheVariablesAndFlagsSetThem(t *testing.T) {
	t.Parallel()
	c, err := parseConfig(nil, env(goodEnv()))
	if err != nil || c.gitCache != domain.DefaultGitCacheLimits() {
		t.Fatalf("default git cache limits = %+v, %v", c.gitCache, err)
	}
	e := goodEnv()
	e["PORTAL_GIT_CACHE_UNUSED"], e["PORTAL_GIT_CACHE_BUDGET_GIB"] = "240h", "5"
	if c, err = parseConfig(nil, env(e)); err != nil || c.gitCache.UnusedFor != 240*time.Hour || c.gitCache.Budget != 5<<30 {
		t.Fatalf("git cache limits from the variables = %+v, %v", c.gitCache, err)
	}
	if c, err = parseConfig([]string{"-git-cache-unused", "0", "-git-cache-budget-gib", "0"}, env(e)); err != nil || c.gitCache.UnusedFor != 0 || c.gitCache.Budget != 0 {
		t.Fatalf("git cache limits turned off by the flags = %+v, %v", c.gitCache, err)
	}
	for _, bad := range [][]string{{"-git-cache-unused", "soon"}, {"-git-cache-unused", "-1h"}, {"-git-cache-budget-gib", "1.5"}, {"-git-cache-budget-gib", "-2"}} {
		if _, err := parseConfig(bad, env(goodEnv())); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}
