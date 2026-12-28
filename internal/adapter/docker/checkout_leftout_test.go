package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// runChangedScript runs the setup's changed script on this host against the work tree in ws, in place of /workspace.
func runChangedScript(t *testing.T, ws string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", "-c", strings.ReplaceAll(changedScript, "/workspace", ws), "sh", "")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	b, err := cmd.CombinedOutput()
	return string(b), err
}

func TestAnUntouchedTreeThatLeftOutASubmoduleIsUnchangedForSetup(t *testing.T) {
	t.Parallel()
	url, host := eoniqShaped(t, []string{"protobuf-c", "ThrowTheSwitch"}, nil)
	ws, out, err := runCheckoutScript(t, url, host)
	if err != nil {
		t.Fatalf("checkout failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "left out protobuf-c/protobuf-c, ThrowTheSwitch/Unity (not covered by the access of this task)") {
		t.Errorf("checkout said %q, want the note to name the two submodules it left out", out)
	}
	if b, err := os.ReadFile(filepath.Join(ws, ".git", "moor-checkout")); err != nil || !regexp.MustCompile("^main at [0-9a-f]{12}\n$").Match(b) {
		t.Errorf("the marker holds %q, %v, want only what was checked out and its commit", b, err)
	}
	if changed, err := runChangedScript(t, ws); err != nil || changed != "" {
		t.Fatalf("the changed script on an untouched tree gave %q, %v, want nothing", changed, err)
	}
}

func TestACheckoutJudgesNoURLOfASubmoduleTheRepositorySetsUpdateNoneFor(t *testing.T) {
	t.Parallel()
	url, host := servedApp(t, nil, nil, func(string) string {
		return "[submodule \"old\"]\n\tpath = old\n\turl = git://example.invalid/a/b\n\tupdate = none\n"
	}, "old")
	if _, out, err := runCheckoutScript(t, url, host); err != nil {
		t.Fatalf("checkout failed over a submodule git never fetches: %v\n%s", err, out)
	}
}

// loggedGit is a directory holding a git that writes each command line to log, then runs the real git.
func loggedGit(t *testing.T) (bin, log string) {
	t.Helper()
	bin, log = t.TempDir(), filepath.Join(t.TempDir(), "git.log")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bin, "git"), "#!/bin/sh\necho \"$*\" >>'"+log+"'\nexec '"+real+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

// TestACheckoutProbesNoURLWithASlashBeforeTheAtOrASchemeInTheSCPForm feeds the user@host:path arm values that only
// look like it: each fails before any ls-remote runs, and git@github.com:owner/name.git still reaches the probe.
func TestACheckoutProbesNoURLWithASlashBeforeTheAtOrASchemeInTheSCPForm(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, url string
		probed    bool
	}{
		{"slash before the at", "evil/b@c:/d", false},
		{"file scheme", "file://" + t.TempDir() + "@x:/r", false},
		{"scp form", "git@github.com:owner/name.git", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			bin, log := loggedGit(t)
			url, host := servedApp(t, nil, nil, func(string) string {
				return "[submodule \"x\"]\n\tpath = x\n\turl = " + c.url + "\n"
			}, "x")
			_, out, _ := runCheckoutScriptIn(t, url, host, bin+":"+os.Getenv("PATH"))
			b, _ := os.ReadFile(log)
			if probed := strings.Contains(string(b), "ls-remote"); probed != c.probed {
				t.Fatalf("ls-remote ran: %v, want %v; git saw:\n%s\ncheckout said: %s", probed, c.probed, b, out)
			}
			if !c.probed && !strings.Contains(out, "is not one moor fetches") {
				t.Errorf("checkout said %q, want it to refuse the url", out)
			}
		})
	}
}
