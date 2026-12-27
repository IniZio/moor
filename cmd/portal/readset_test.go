package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

// shopDefault is the head of shop-web's default branch in the fake GitHub.
const shopDefault = "d1f0a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9"

// declare makes the head of repo's default branch head, with a .gitmodules whose submodules have these urls.
func (r *hookRig) declare(repo, head string, urls ...string) {
	r.fake.SetTree(repo, githubtest.Tree{Commit: head})
	r.fake.SetFile(repo, head, gitModulesFile, gitModules(urls...))
}

func gitModules(urls ...string) string {
	var b strings.Builder
	for _, u := range urls {
		b.WriteString("[submodule \"" + u + "\"]\n\tpath = " + u + "\n\turl = " + u + "\n")
	}
	return b.String()
}

func policyOf41(r *hookRig) reply {
	return r.do(asProxy(http.MethodGet, "/internal/policy/41", newTokens(r.key).mint("41", domain.BoxProxy), ""))
}

func TestATaskReadsItsRepositoryAndTheSubmodulesItsDefaultBranchDeclaresAndNoOther(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.allow("example-org/billing")
	r.seed(pushing("41"))
	policyOf41(r).has(t, http.StatusOK, `"allowed":[{"host":"github.com","path":"example-org/shop-web"},{"host":"github.com","path":"example-org/ui-kit"}]`)

	r.value("41", `{"task":"41","credential":"github"}`).has(t, http.StatusOK, "fake-token-4242")
	if repos, perms := r.lastToken(t); len(repos) != 1 || repos[0] != "shop-web" || perms["contents"] != "write" {
		t.Errorf("the own token asked for %v on %v", perms, repos)
	}
	r.value("41", `{"task":"41","credential":"github","repository":"example-org/ui-kit"}`).has(t, http.StatusOK, "fake-token-4242")
	if repos, perms := r.lastToken(t); !readOnly(repos, perms, "ui-kit") {
		t.Errorf("the submodule's token asked for %v on %v", perms, repos)
	}

	minted := len(r.fake.TokenRequests())
	why := domain.NotReadable("example-org/billing")
	r.value("41", `{"task":"41","credential":"github","repository":"example-org/billing"}`).has(t, http.StatusFailedDependency, why)
	if got := len(r.fake.TokenRequests()); got != minted {
		t.Errorf("%d tokens were minted for an installed repository the task may not read", got-minted)
	}
	report := `{"task":"41","host":"github.com","port":443,"method":"GET","path":"/example-org/billing.git/info/refs","rule":"github-git",` +
		`"reason":"request_not_allowed","detail":"` + why + `"}`
	r.do(asProxy(http.MethodPost, "/internal/blocked", newTokens(r.key).mint("41", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	if text, _ := toolText(t, r.do(toolCall("41", r.taskToken("41"), "refused"))); !strings.Contains(text, "GET /example-org/billing.git/info/refs\t"+why+"\t") {
		t.Errorf("the refused tool lists:\n%s", text)
	}
}

func TestASubmoduleOnlyThePullRequestDeclaresIsRefusedUntilItMerges(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.allow("example-org/admin-tools")
	r.fake.SetFile("example-org/shop-web", "5f0e2b19c4d7", gitModulesFile, gitModules("../ui-kit.git", "../admin-tools.git"))
	r.do(signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)).has(t, http.StatusAccepted)
	box := newTokens(r.key).mint("1", domain.BoxProxy)
	r.do(asProxy(http.MethodGet, "/internal/policy/1", box, "")).has(t, http.StatusOK, `"path":"example-org/ui-kit"`)
	r.do(asProxy(http.MethodPost, "/internal/credentials/value", box, `{"task":"1","credential":"github","repository":"example-org/admin-tools"}`)).
		has(t, http.StatusFailedDependency, domain.NotReadable("example-org/admin-tools"))
}

func TestThePolicyReadsGitModulesOncePerDefaultBranchCommit(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.seed(seeded("41", 1, domain.Running, "Mia"))
	for range 3 {
		policyOf41(r).has(t, http.StatusOK, `"path":"example-org/ui-kit"`)
	}
	if n := r.fake.Count(http.MethodGet, "/repos/example-org/shop-web/contents/"); n != 1 {
		t.Errorf(".gitmodules was read %d times", n)
	}
}

func TestAPinnedSkillSourceIsReadWithATokenForItAlone(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), skillpack.LockFile: lockOf(pinEntry(sharedPath, strings.Repeat("a", 40), "lint"))})
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", idleFetched(h))
	shop := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	got, err := newReadSets(stubForge{}, nil, h.pinnedRepos).For(context.Background(), domain.RepoSettings(shop), "")
	want := []domain.ReadMember{{Repo: shop, Reason: domain.ReadOwn}, {Repo: sharedRepo, Reason: domain.ReadPin}}
	if err != nil || len(got.Members) != 2 || got.Members[0] != want[0] || got.Members[1] != want[1] {
		t.Fatalf("read set %+v, %v", got.Members, err)
	}
}

// stubForge is a forge whose default branches are heads and whose .gitmodules files are modules, or that fails. It
// serves the repositories public names with no token, and fails that ask with publicFail; asked counts those asks.
type stubForge struct {
	heads      map[domain.Repo]domain.Commit
	modules    map[domain.Commit]string
	fail       error
	public     map[domain.Repo]bool
	publicFail error
	asked      *int
}

func (s stubForge) DefaultCommit(_ context.Context, repo domain.Repo) (domain.Commit, error) {
	return s.heads[repo], s.fail
}

func (s stubForge) FileAt(_ context.Context, _ domain.Repo, commit domain.Commit, _ string) ([]byte, error) {
	return []byte(s.modules[commit]), nil
}

func (s stubForge) Public(_ context.Context, repo domain.Repo) (bool, error) {
	if s.asked != nil {
		*s.asked++
	}
	return s.public[repo], s.publicFail
}

func TestAForgeThatCannotBeReachedFailsTheStartWithTheReason(t *testing.T) {
	t.Parallel()
	reads := newReadSets(stubForge{fail: errors.New("dial tcp: connection refused")}, nil, nil)
	_, err := readsFirst(reads, func(context.Context, domain.Task) (string, error) { return "make setup", nil })(context.Background(), domain.Task{ID: "t1", Repo: shopWeb})
	var refused *machine.RefusedStart
	if !errors.As(err, &refused) || refused.Reason != "the submodules example-org/shop-web declares on its default branch could not be read from GitHub: read the default branch head: dial tcp: connection refused" {
		t.Fatalf("the start got %v", err)
	}
}

func TestASubmoduleTheDefaultBranchDropsIsRefusedOnceItsHeadIsReadAgain(t *testing.T) {
	t.Parallel()
	ui := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	forge := stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": gitModules("../ui-kit.git"), "c2": ""}}
	reads := newReadSets(forge, func(context.Context) ([]domain.Repo, error) { return []domain.Repo{shopWeb, ui}, nil }, nil)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	reads.now = func() time.Time { return now }
	members := func() int {
		s, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), "")
		if err != nil {
			t.Fatal(err)
		}
		return len(s.Members)
	}
	if n := members(); n != 2 {
		t.Fatalf("%d members before the drop", n)
	}
	forge.heads[shopWeb] = "c2"
	if n := members(); n != 2 {
		t.Errorf("%d members while the head read is fresh", n)
	}
	now = now.Add(headFresh)
	if n := members(); n != 1 {
		t.Errorf("%d members once the head is read again, want the own repository alone", n)
	}
}

func TestARepoSpecReadJoinsTheReadSetWhenTheAppIsInstalledOnIt(t *testing.T) {
	t.Parallel()
	shared := domain.Repo{Host: "github.com", Path: "example-org/shared"}
	forge := stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": ""}}
	reads := newReadSets(forge, func(context.Context) ([]domain.Repo, error) { return []domain.Repo{shopWeb, shared}, nil }, nil)
	reads.specReads = func(context.Context, domain.SettingsRepo) ([]domain.Repo, error) { return []domain.Repo{shared}, nil }
	s, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.Members, domain.ReadMember{Repo: shared, Reason: domain.ReadSpec}) {
		t.Fatalf("members %+v, want %s read for the repo spec", s.Members, shared.Path)
	}
	if err := admitReads(reads)(context.Background(), domain.Task{ID: "t1", Repo: shopWeb}); err != nil {
		t.Fatalf("a readable spec read refused the start: %v", err)
	}
}

func TestARepoSpecReadTheAppIsNotInstalledOnFailsTheStart(t *testing.T) {
	t.Parallel()
	missing := domain.Repo{Host: "github.com", Path: "example-org/missing"}
	forge := stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": ""}}
	reads := newReadSets(forge, func(context.Context) ([]domain.Repo, error) { return []domain.Repo{shopWeb}, nil }, nil)
	reads.specReads = func(context.Context, domain.SettingsRepo) ([]domain.Repo, error) { return []domain.Repo{missing}, nil }
	err := admitReads(reads)(context.Background(), domain.Task{ID: "t1", Repo: shopWeb})
	var refused *machine.RefusedStart
	if !errors.As(err, &refused) || !strings.HasPrefix(refused.Reason, domain.NotReadable("example-org/missing")) {
		t.Fatalf("the start got %v, want it refused as a repository off the read set", err)
	}
	s, err := reads.For(context.Background(), domain.RepoSettings(shopWeb), "")
	if err != nil || len(s.Members) != 1 {
		t.Fatalf("a running task's read set %+v, %v: want its own repository alone", s.Members, err)
	}
}
