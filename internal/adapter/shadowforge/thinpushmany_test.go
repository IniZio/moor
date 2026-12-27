package shadowforge_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
)

// lockfileOf is lockfile with a name in each line, so each file has a version of its own.
func lockfileOf(name string, change int) string {
	var b strings.Builder
	for i := range 20000 {
		b.WriteString(name + "-" + strconv.Itoa(i) + "\n")
	}
	return b.String() + strconv.Itoa(change) + "\n"
}

// bloblessBox is a Box whose clone came from the git cache, not through the copy, with count lock files whose old
// versions the blobless copy never fetched, and a branch that changes every one of them.
func bloblessBox(t *testing.T, a *arm, count int, seed ...func(*shadowforge.Seed)) (dir, url string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src")
	mustGit(t, ".", "clone", "-q", a.bare, src)
	for i := range count {
		commitFile(t, src, "lock-"+strconv.Itoa(i), lockfileOf("pkg"+strconv.Itoa(i), 0))
	}
	mustGit(t, src, "push", "-q", "origin", "main")
	_, url = a.mustOpen(t, a.view(), seed...)
	dir = filepath.Join(t.TempDir(), "box")
	mustGit(t, ".", "clone", "-q", "--filter=blob:none", a.up, dir)
	mustGit(t, dir, "remote", "set-url", "--push", "origin", url)
	mustGit(t, dir, "switch", "-q", "-c", "try/locks")
	for i := range count {
		if err := os.WriteFile(filepath.Join(dir, "lock-"+strconv.Itoa(i)), []byte(lockfileOf("pkg"+strconv.Itoa(i), 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustGit(t, dir, "commit", "-q", "-am", "bump")
	return dir, url
}

// gitSince251 is true when the test's git is 2.51 or newer, whose fetch inside receive-pack's quarantine always fails.
func gitSince251(t *testing.T) bool {
	t.Helper()
	m := regexp.MustCompile(`git version 2\.(\d+)`).FindStringSubmatch(mustGit(t, ".", "version"))
	if m == nil {
		return true
	}
	minor, err := strconv.Atoi(m[1])
	return err != nil || minor >= 51
}

// A push of several files, each against an old version the copy lacks, lands, thin or not.
func TestAPushOfManyFilesAgainstOldVersionsTheCopyLacksLandsThinOrNot(t *testing.T) {
	for _, flag := range []string{"--thin", "--no-thin"} {
		t.Run(flag, func(t *testing.T) {
			a := newArm(t)
			dir, url := bloblessBox(t, a, 6)
			if out, err := git(t, dir, "push", flag, "origin", "try/locks"); err != nil {
				t.Fatalf("a %s push of 6 files against old versions the copy lacks: %v %s", flag, err, out)
			}
			if got, want := refs(t, url)["refs/heads/try/locks"], mustGit(t, dir, "rev-parse", "HEAD"); got != want {
				t.Errorf("the copy has try/locks at %q, want %s", got, want)
			}
		})
	}
}

// Past the most old files one push may need fetched, the push is refused, and git shows the pusher why.
func TestAPushNeedingMoreOldFilesThanTheCopyFetchesIsRefusedWithWhy(t *testing.T) {
	if !gitSince251(t) {
		t.Skip("git before 2.51 fetches a missing base inside receive-pack's quarantine itself, so the copy has none to fetch; the Docker test runs this under the proxy image's git")
	}
	a := newArm(t)
	dir, url := bloblessBox(t, a, 6, func(s *shadowforge.Seed) { s.MaxBases = 2 })
	out, err := git(t, dir, "push", "origin", "try/locks")
	if err == nil || !strings.Contains(out, "remote: the Try's copy of GitHub holds no old version of more than 2 files this push changes") {
		t.Errorf("the push of 6 files with 2 allowed gave %v %q, want a refusal that says why", err, out)
	}
	if got := refs(t, url)["refs/heads/try/locks"]; got != "" {
		t.Errorf("the copy has try/locks at %s after a refused push", got)
	}
}
