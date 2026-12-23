package shadowforge_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
)

// pushTo pushes one new commit with subject, on the commit of from in a clone of the copy at url, to branch, and
// gives the commit.
func pushTo(t *testing.T, url, from, branch, subject string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shop")
	mustGit(t, ".", "clone", "-q", "--branch", from, url, dir)
	if err := os.WriteFile(filepath.Join(dir, "pushed-"+subject+".txt"), []byte(subject), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-q", "-m", subject)
	mustGit(t, dir, "push", "-q", "origin", "HEAD:refs/heads/"+branch)
	return mustGit(t, dir, "rev-parse", "HEAD")
}

// branchOf is the made branch called name, and whether Made lists one.
func branchOf(t *testing.T, sh *shadowforge.Shadow, name string) (domain.ShadowBranch, bool) {
	t.Helper()
	m, err := sh.Made(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range m.Branches {
		if b.Name == name {
			return b, true
		}
	}
	return domain.ShadowBranch{}, false
}

func wantBranch(t *testing.T, sh *shadowforge.Shadow, name, sha string, subjects ...string) {
	t.Helper()
	b, ok := branchOf(t, sh, name)
	if !ok || b.SHA != sha || !slices.Equal(b.Subjects, subjects) {
		t.Errorf("made %s is %+v (listed %v), want %s with subjects %q", name, b, ok, sha, subjects)
	}
}

// A push to the default branch lands in the copy, and Made lists the branch with the commits the arm pushed.
func TestAPushToTheDefaultBranchLandsAndIsListed(t *testing.T) {
	a := newArm(t)
	sh, url := a.mustOpen(t, a.view())
	pushed := pushTo(t, url, "main", "main", "to main")
	if got := head(t, url, "refs/heads/main"); got != pushed {
		t.Fatalf("main of the copy is at %q, want the pushed %s", got, pushed)
	}
	wantBranch(t, sh, "main", pushed, "to main")
}

// A second copy over the same store has main at the pushed commit and lists the same.
func TestASecondCopyHasTheDefaultBranchWhereTheArmPushedIt(t *testing.T) {
	a := newArm(t)
	_, ua := a.mustOpen(t, a.view())
	pushed := pushTo(t, ua, "main", "main", "to main")
	b, ub := a.mustOpen(t, a.view())
	if got := head(t, ub, "refs/heads/main"); got != pushed {
		t.Fatalf("main of the second copy is at %q, want the pushed %s", got, pushed)
	}
	wantBranch(t, b, "main", pushed, "to main")
}

// Once the arm moved the default branch, a branch it pushes from the seed's commit lists only its own commits.
func TestABranchPushedAfterTheDefaultBranchMovedListsItsOwnCommits(t *testing.T) {
	a := newArm(t)
	sh, url := a.mustOpen(t, a.view())
	pushTo(t, url, "main", "main", "to main")
	own := pushTo(t, url, "feature", "try/own", "own")
	wantBranch(t, sh, "try/own", own, "own")
}

// A branch the seed had lists the commits the arm added to it, and not the commits the seed gave it.
func TestABranchTheSeedHadListsOnlyTheCommitsTheArmAdded(t *testing.T) {
	a := newArm(t)
	sh, url := a.mustOpen(t, a.view())
	pushed := pushTo(t, url, "feature", "feature", "on feature")
	wantBranch(t, sh, "feature", pushed, "on feature")
}

// A delete and a tag are refused with the proxy's words, and the pull request refs of the copy stay its own.
func TestTheCopyStillRefusesADeleteATagAndAWriteOfRefsPull(t *testing.T) {
	for _, c := range []struct{ name, refspec, why string }{
		{"delete", ":feature", "deleting a branch is not allowed from a task"},
		{"tag", "HEAD:refs/tags/v1", "pushing tags is not allowed from a task"},
		{"refs/pull", "HEAD:refs/pull/9/head", "refs/pull is the forge's own, a push cannot write it"},
	} {
		t.Run(c.name, func(t *testing.T) { refusedPush(t, c.refspec, c.why) })
	}
}
