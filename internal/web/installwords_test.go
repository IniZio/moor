package web

import (
	"strings"
	"testing"
)

func TestInstallScriptEndsInSentences(t *testing.T) {
	t.Parallel()
	script := installScriptOf(t, releasedConfig()).body
	res := runInstall(t, script, installRun{os: "Linux", arch: "x86_64"})
	want := []string{
		"moor is installed in " + res.home + "/.local/bin.",
		`Add it to your PATH: export PATH="$HOME/.local/bin:$PATH"`,
		"Next: moor login -portal " + installPortal,
	}
	if got := strings.Split(strings.TrimRight(res.stdout, "\n"), "\n"); res.exit != 0 || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("exit %d, lines %q, want %q", res.exit, got, want)
	}
	onPath := runInstall(t, script, installRun{os: "Linux", arch: "x86_64", onPath: true})
	if strings.Contains(onPath.stdout, "PATH") {
		t.Errorf("with ~/.local/bin on PATH it says %q", onPath.stdout)
	}
}
