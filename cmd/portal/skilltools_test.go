package main

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/cli"
)

// The manual is typed by hand, so a tool renamed or dropped in the server would leave the manual naming one that an
// agent can never call.
func TestEveryToolTheSkillNamesIsOneAPersonsAgentIsServed(t *testing.T) {
	t.Parallel()
	if len(cli.AgentTools) == 0 {
		t.Fatal("moor skill names no agent tools")
	}
	r := newTryRig(t)
	names := r.toolNames("/mcp", r.as(homeWriter).session())
	for _, n := range cli.AgentTools {
		if !slices.Contains(names, n) {
			t.Errorf("moor skill names %s, which /mcp does not serve: %v", n, names)
		}
	}
}
