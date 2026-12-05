package e2e

import (
	"slices"
	"strings"
	"testing"
)

// Each model's launcher takes away its harness's own ask-the-person tool, which would hold the agent at a dialog no
// one sees, so a question can only go through moor's ask tool. A stub on PATH records the launch line.
func TestEachLauncherTakesAwayItsHarnesssOwnAskTool(t *testing.T) {
	dockerTest(t)
	for name, want := range map[string][]string{"claude": {"--disallowedTools", "AskUserQuestion"}, "grok": {"--disallowed-tools", "AskQuestion"}} {
		stub := "/tmp/stub/" + name
		script := "mkdir -p /tmp/stub && printf '%s\n' '#!/bin/sh' 'printf \"%s\\n\" \"$@\"' > " + stub + " && chmod +x " + stub +
			" && echo notes > /tmp/i.md && PATH=/tmp/stub:$PATH MOOR_INSTRUCTIONS=/tmp/i.md TASK_PROMPT=p exec /usr/local/lib/harness/" + name
		out, err := runCmd("docker", "run", "--rm", "--entrypoint", "bash.real", image("desk"), "-c", script)
		args := strings.Split(strings.TrimSpace(out), "\n")
		if i := slices.Index(args, want[0]); err != nil || i < 0 || i+1 >= len(args) || args[i+1] != want[1] {
			t.Errorf("%s launched with %q (%v), want %s %s", name, args, err, want[0], want[1])
		}
	}
}
