package proxy

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestABranchPatternMatchesTheBranchesItNames(t *testing.T) {
	cases := []struct {
		pattern, branch string
		want            bool
	}{
		{"main", "main", true},
		{"main", "Main", true},
		{"main", "mainline", false},
		{"main", "feature/main", false},
		{"release/**", "release/1.0", true},
		{"release/**", "release/1.0/hotfix", true},
		{"release/**", "releases/1", false},
		{"release/*", "release/1.0", true},
		{"release/*", "release/1.0/hotfix", false},
		{"hotfix-*", "hotfix-12", true},
		{"hotfix-*", "hotfix/12", false},
		{"**", "any/branch/at/all", true},
		{"deploy/*/prod", "deploy/eu/prod", true},
		{"deploy/*/prod", "deploy/eu/west/prod", false},
	}
	for _, c := range cases {
		p, err := domain.ParseBranchPattern(c.pattern)
		if err != nil {
			t.Fatalf("%q: %v", c.pattern, err)
		}
		if got := branchMatches(p, c.branch); got != c.want {
			t.Errorf("%q matches %q = %v, want %v", c.pattern, c.branch, got, c.want)
		}
	}
}
