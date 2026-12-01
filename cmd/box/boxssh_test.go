package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoxSSHRunsTheCommandOnTheGivenTargetWithTheDesksKey(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, "args")
	fake := "#!/bin/sh\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done > " + rec + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "../../images/desk/box-ssh", "rootless@t-box-api", "echo a; echo b")
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("box-ssh: %v: %s", err, out)
	}
	got, _ := os.ReadFile(rec)
	for _, want := range []string{"[-p][2222]", "[-i][/keys/id]", "[rootless@t-box-api][echo a; echo b]"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("ssh was run with %s, want %s in it", got, want)
		}
	}
}

func TestBoxSSHWithNoTargetIsAUsageError(t *testing.T) {
	if err := exec.Command("bash", "../../images/desk/box-ssh").Run(); err == nil {
		t.Error("box-ssh with no target succeeded")
	}
}
