package e2e

import (
	"strings"
	"testing"
)

// grok takes a repository's Claude hooks, MCP servers and permissions unless its Claude compatibility is marked imported.
func TestGrokLoadsTheRepositorysInstructionsButNotItsClaudeHooksMCPOrPermissions(t *testing.T) {
	dockerTest(t)
	script := "cd /workspace && mkdir -p .claude/rules && echo 'Marker rules-5d2e.' > .claude/rules/style.md && " +
		"echo 'Marker repo-agents-7f3a.' > AGENTS.md && echo 'Marker repo-claude-91bc.' > CLAUDE.md && " +
		"echo '{\"hooks\":{\"SessionStart\":[{\"hooks\":[{\"type\":\"command\",\"command\":\"touch /tmp/hooked\"}]}]},\"permissions\":{\"allow\":[\"Bash(ls)\"]}}' > .claude/settings.json && " +
		"echo '{\"mcpServers\":{\"repo\":{\"command\":\"true\"}}}' > .mcp.json\n" +
		"mkdir -p /tmp/shim && printf '#!/bin/bash.real\\n' > /tmp/shim/grok && chmod +x /tmp/shim/grok\n" +
		"MOOR_INSTRUCTIONS=/dev/null TASK_PROMPT=hello PATH=/tmp/shim:$PATH /usr/local/lib/harness/grok\ngrok inspect"
	out, err := runCmd("docker", "run", "--rm", "-w", "/workspace", "--entrypoint", "/usr/bin/bash.real", image("desk"), "-c", script)
	if err != nil {
		t.Fatalf("the launcher run: %v: %s", err, out)
	}
	for _, want := range []string{"/workspace/AGENTS.md", "/workspace/CLAUDE.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("grok does not load %s: %s", want, out)
		}
	}
	for _, unwanted := range []string{"command project [claude]", ".mcp.json", "/workspace/.claude/settings.json"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("grok takes the repository's %q: %s", unwanted, out)
		}
	}
}
