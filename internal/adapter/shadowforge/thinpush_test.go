package shadowforge_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// lockfile is a lock file of 20000 lines, the last one changed by change, so git sends one version as a delta of the other.
func lockfile(change int) string {
	var b strings.Builder
	for i := range 20000 {
		b.WriteString("pkg-" + strconv.Itoa(i) + "\n")
	}
	return b.String() + strconv.Itoa(change) + "\n"
}

// A Box whose clone came from the git cache, not through the copy, pushes a change to a file whose old version the
// blobless copy never fetched, and of a second such file. git sends a thin pack against that version, and the push lands.
func TestAThinPushAgainstAFileTheCopyLacksLands(t *testing.T) {
	needsGit251(t)
	a := newArm(t)
	src := filepath.Join(t.TempDir(), "src")
	mustGit(t, ".", "clone", "-q", a.bare, src)
	commitFile(t, src, "uv.lock", lockfile(0))
	commitFile(t, src, "package-lock.json", lockfile(10))
	mustGit(t, src, "push", "-q", "origin", "main")
	sh, url := a.mustOpen(t, a.view())
	dir := filepath.Join(t.TempDir(), "box")
	mustGit(t, ".", "clone", "-q", "--filter=blob:none", a.up, dir)
	mustGit(t, dir, "remote", "set-url", "--push", "origin", url)
	mustGit(t, dir, "switch", "-q", "-c", "try/lock")
	commitFile(t, dir, "uv.lock", lockfile(1))
	commitFile(t, dir, "package-lock.json", lockfile(11))
	if out, err := git(t, dir, "push", "origin", "try/lock"); err != nil {
		t.Fatalf("a thin push against a uv.lock the copy lacks: %v %s", err, out)
	}
	if got, want := refs(t, url)["refs/heads/try/lock"], mustGit(t, dir, "rev-parse", "HEAD"); got != want {
		t.Errorf("the copy has try/lock at %q, want %s", got, want)
	}
	wantBasesFetched(t, sh, 1)
}
