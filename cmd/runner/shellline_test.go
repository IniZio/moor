package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A person's shell in a Box starts as ssh starts it, through the session shell that reads the session env, so curl
// there goes through the Box's proxy as it does over ssh and in box_exec.
func TestABoxShellStartsTheSessionShellSSHStarts(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session-env"), []byte("export HTTPS_PROXY='http://proxy:3128'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\n. \"$HOME/.ssh/session-env\"\necho \"session shell $# $HTTPS_PROXY\"\n"
	if err := os.WriteFile(filepath.Join(dir, "ns-shell"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", shellLine)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the shell line failed: %v, printed %q", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "session shell 0 http://proxy:3128" {
		t.Fatalf("the shell line printed %q, want the session shell with no arguments and the proxy", got)
	}
}
