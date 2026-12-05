package domain

import (
	"errors"
	"strings"
	"testing"
)

const (
	docsRepo = "github.com/example-org/docs-site"
	docsTip  = "5f0e2b19c4d7a1b2c3d4e5f60718293a4b5c6d7e"
	docsNext = "0123456789abcdef0123456789abcdef01234567"
)

var docs = Repo{Host: DefaultRepoHost, Path: "example-org/docs-site"}

func TestALockGainsARepositoryClonedLateWithItsTreeForEveryLaterStart(t *testing.T) {
	l := Lock{Repos: []LockRepo{{Repo: "github.com/example-org/shop-web", Commit: "4e1a9c2b7f", Tree: true}}, Layout: LayoutPerRepo}
	if c, err := l.CloneCommit(docs, ""); err != nil || c != "" {
		t.Fatalf("a repository the lock has no commit of clones at %q (%v), want the tip the runner resolves", c, err)
	}
	if changed, err := l.Cloned(docs, docsTip); err != nil || !changed {
		t.Fatalf("the first clone changed %v (%v), want the lock to gain it", changed, err)
	}
	if !l.TreeOf(docs) || l.CommitOf(docs) != docsTip || len(l.Repos) != 2 {
		t.Fatalf("the lock holds %+v, want docs-site's tree at its commit", l.Repos)
	}
	shop := Repo{Host: DefaultRepoHost, Path: "example-org/shop-web"}
	task := Task{Repo: shop, Lock: &l, Repos: []TaskRepo{{Repo: docs, Actions: []ForgeAction{ForgeRead}}}}
	if got := task.Prefetched(); len(got) != 2 || got[1] != docs {
		t.Fatalf("a later start brings in %v, want docs-site too", got)
	}
}

func TestASecondCloneAtTheRecordedCommitChangesNothing(t *testing.T) {
	l := Lock{Repos: []LockRepo{{Repo: docsRepo, Commit: docsTip, Tree: true}}}
	if c, err := l.CloneCommit(docs, ""); err != nil || c != docsTip {
		t.Fatalf("a second clone asks for %q (%v), want the recorded commit", c, err)
	}
	if changed, err := l.Cloned(docs, docsTip); err != nil || changed || len(l.Repos) != 1 {
		t.Fatalf("a second clone at the same commit changed %v (%v), lock %+v", changed, err, l.Repos)
	}
}

func TestALockFillsTheCommitOfARepositoryItNamedWithNoTree(t *testing.T) {
	l := Lock{Repos: []LockRepo{{Repo: docsRepo}}, Unknown: map[string]string{CommitKey(docsRepo): "no read"}}
	if changed, err := l.Cloned(docs, docsTip); err != nil || !changed || !l.TreeOf(docs) || l.CommitOf(docs) != docsTip || len(l.Repos) != 1 {
		t.Fatalf("the clone changed %v (%v), lock %+v", changed, err, l.Repos)
	}
	if _, ok := l.Unknown[CommitKey(docsRepo)]; ok {
		t.Fatalf("the lock still says it lacks docs-site's commit: %v", l.Unknown)
	}
}

func TestACloneAtAnotherRefThanTheRecordedCommitIsRefused(t *testing.T) {
	l := Lock{Repos: []LockRepo{{Repo: docsRepo, Commit: docsTip, Tree: true}}}
	for _, ref := range []string{docsTip, docsTip[:12]} {
		if c, err := l.CloneCommit(docs, ref); err != nil || c != docsTip {
			t.Errorf("ref %s asks for %q (%v), want the recorded commit", ref, c, err)
		}
	}
	want := "example-org/docs-site is recorded at 5f0e2b19c4d7 for this task, so every start of it reads that commit: call forge_clone without ref"
	for _, ref := range []string{"main", docsNext, "5f0e"} {
		if _, err := l.CloneCommit(docs, ref); !errors.Is(err, ErrRefused) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("ref %s gave %v, want refused: %s", ref, err, want)
		}
	}
	if changed, err := l.Cloned(docs, docsNext); !errors.Is(err, ErrRefused) || changed || l.CommitOf(docs) != docsTip {
		t.Errorf("a clone at another commit changed %v (%v), lock %+v", changed, err, l.Repos)
	}
}

func TestAForgeRefIsABranchTagOrCommitNameOnly(t *testing.T) {
	for _, ok := range []string{"main", "v1.2.0", "feature/login", docsTip} {
		if got, err := ParseForgeRef(ok); err != nil || got != ok {
			t.Errorf("%q read as %q (%v)", ok, got, err)
		}
	}
	for _, bad := range []string{"", "-u", "--upload-pack=x", "main..dev", "a//b", "a/", "HEAD~1", "main:path", "@{-1}", "a b", strings.Repeat("a", 201)} {
		if _, err := ParseForgeRef(bad); err == nil {
			t.Errorf("%q was taken as a ref", bad)
		}
	}
}

func TestTheNextStepAfterAnApplyNamesForgeCloneForEachReadAdded(t *testing.T) {
	task := Task{Repos: []TaskRepo{{Repo: Repo{Host: DefaultRepoHost, Path: "example-org/ui-kit"}, Actions: []ForgeAction{ForgePush}}}}
	changes := []GrantChange{
		{Repo: docs, Added: []ForgeAction{ForgeRead}},
		{Repo: Repo{Host: DefaultRepoHost, Path: "example-org/ui-kit"}, Added: []ForgeAction{ForgeRead}},
		{Repo: Repo{Host: DefaultRepoHost, Path: "example-org/api"}, Added: []ForgeAction{ForgePush, ForgePullRequest}},
		{Repo: Repo{Host: DefaultRepoHost, Path: "example-org/old"}, Removed: []ForgeAction{ForgeRead}},
	}
	reads := task.ReadsAdded(changes)
	if len(reads) != 2 || reads[0] != docs || reads[1].Path != "example-org/api" {
		t.Fatalf("reads added %v, want docs-site and api", reads)
	}
	want := "Call forge_clone for example-org/docs-site and example-org/api to check each out under /workspace."
	if got := CloneLine(reads); got != want {
		t.Errorf("two reads give %q, want %q", got, want)
	}
	want = "Call forge_clone for example-org/docs-site to check it out at /workspace/docs-site."
	if got := CloneLine(reads[:1]); got != want {
		t.Errorf("one read gives %q, want %q", got, want)
	}
	if got := CloneLine(nil); got != "" {
		t.Errorf("no read gives %q, want nothing", got)
	}
}
