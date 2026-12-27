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
func bloblessBox(t *testing.T, a *arm, count int, seed ...func(*shadowforge.Seed)) (sh *shadowforge.Shadow, dir, url string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src")
	mustGit(t, ".", "clone", "-q", a.bare, src)
	for i := range count {
		commitFile(t, src, "lock-"+strconv.Itoa(i), lockfileOf("pkg"+strconv.Itoa(i), 0))
	}
	mustGit(t, src, "push", "-q", "origin", "main")
	sh, url = a.mustOpen(t, a.view(), seed...)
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
	return sh, dir, url
}

// needsGit251 skips a test of the copy's fetch of a push's old files under a git before 2.51, which fetches a missing
// file inside receive-pack's quarantine itself, so the copy has none to fetch and the test would pass whatever it does.
func needsGit251(t *testing.T) {
	t.Helper()
	version := mustGit(t, ".", "version")
	m := regexp.MustCompile(`git version 2\.(\d+)`).FindStringSubmatch(version)
	if m == nil {
		return
	}
	if minor, err := strconv.Atoi(m[1]); err == nil && minor < 51 {
		t.Skipf("%s fetches a missing old file inside receive-pack's quarantine itself, so the copy fetches none: the Docker test TestAPushToABloblessShadowLandsUnderTheProxyImagesGit runs this under the proxy image's git", strings.TrimSpace(version))
	}
}

// wantBasesFetched fails t unless sh fetched at least want old files for pushes, outside receive-pack's quarantine.
func wantBasesFetched(t *testing.T, sh *shadowforge.Shadow, want int64) {
	t.Helper()
	if got := shadowforge.BasesFetched(sh); got < want {
		t.Errorf("the copy fetched %d old files for the push, want at least %d: git did not ask it for the push's old files", got, want)
	}
}

// A push of several files, each against an old version the copy lacks, lands, thin or not.
func TestAPushOfManyFilesAgainstOldVersionsTheCopyLacksLandsThinOrNot(t *testing.T) {
	needsGit251(t)
	for _, flag := range []string{"--thin", "--no-thin"} {
		t.Run(flag, func(t *testing.T) {
			a := newArm(t)
			sh, dir, url := bloblessBox(t, a, 6)
			if out, err := git(t, dir, "push", flag, "origin", "try/locks"); err != nil {
				t.Fatalf("a %s push of 6 files against old versions the copy lacks: %v %s", flag, err, out)
			}
			if got, want := refs(t, url)["refs/heads/try/locks"], mustGit(t, dir, "rev-parse", "HEAD"); got != want {
				t.Errorf("the copy has try/locks at %q, want %s", got, want)
			}
			wantBasesFetched(t, sh, 1)
		})
	}
}

// Past the most old files one push may need fetched, the push is refused, and git shows the pusher why.
func TestAPushNeedingMoreOldFilesThanTheCopyFetchesIsRefusedWithWhy(t *testing.T) {
	needsGit251(t)
	a := newArm(t)
	sh, dir, url := bloblessBox(t, a, 6, func(s *shadowforge.Seed) { s.MaxBases = 2 })
	out, err := git(t, dir, "push", "origin", "try/locks")
	if err == nil || !strings.Contains(out, "remote: the Try's copy of GitHub holds no old version of more than 2 files this push changes") {
		t.Errorf("the push of 6 files with 2 allowed gave %v %q, want a refusal that says why", err, out)
	}
	if got := refs(t, url)["refs/heads/try/locks"]; got != "" {
		t.Errorf("the copy has try/locks at %s after a refused push", got)
	}
	if got := shadowforge.BasesFetched(sh); got != 2 {
		t.Errorf("the copy fetched %d old files for the push, want the 2 allowed", got)
	}
}
