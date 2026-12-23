package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// docsRule is a push rule on shop-lib's default branch that allows changes under docs/.
var docsRule = []domain.PushRule{{Branches: []string{"main"}, Paths: []string{"docs/**"}}}

// libRuleSpec is the dependency spec granted a read of shop-lib and the push rule docsRule there.
var libRuleSpec = strings.Replace(dependencySpec, "    \".\": [push, pull_request]\n",
	"    \".\": [push, pull_request]\n    \"example-org/shop-lib\": [read, {push: {branches: [main], paths: [\"docs/**\"]}}]\n", 1)

// ruledLibTask is copiesTask with shop-lib granted lib and the push rules rules, as a start resolves the grants.
func ruledLibTask(t *testing.T, id string, pin domain.Commit, lib []domain.ForgeAction, rules []domain.PushRule) domain.Task {
	t.Helper()
	task := copiesTask(id, []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}, "")
	repos, err := domain.ResolveGrants([]domain.ForgeGrant{
		{Here: true, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}},
		{Repo: shopLib, Actions: lib, Pushes: rules},
	}, task.Repo)
	if err != nil {
		t.Fatal(err)
	}
	for i := range repos {
		if repos[i].Repo == shopLib {
			repos[i].Commit = pin
		}
	}
	task.Repos = repos
	return task
}

// commitFile writes name in dir and commits it with subject, through the agent's environment.
func commitFile(t *testing.T, env []string, dir, name, subject string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(subject+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	agent(t, env, dir, "git", "add", name)
	agent(t, env, dir, "git", "commit", "-q", "-m", subject)
}

// libMain is the branch main in the stored copy of shop-lib of task id, false when the copy holds none.
func libMain(t *testing.T, r *tryRig, id string) (domain.ShadowBranch, bool) {
	t.Helper()
	saved, _, err := r.app.store().LoadCopy(context.Background(), domain.TaskID(id), shopLib, 0)
	if err != nil {
		t.Fatalf("load the stored copy of shop-lib: %v", err)
	}
	i := slices.IndexFunc(saved.Made.Branches, func(b domain.ShadowBranch) bool { return b.Name == "main" })
	if i < 0 {
		return domain.ShadowBranch{}, false
	}
	return saved.Made.Branches[i], true
}

// A Try's task whose saved task gives a push rule on shop-lib's main pushes there twice through its Box egress proxy.
// The second push's old commit is only in the copy. Both land in the stored copy of shop-lib, and GitHub gets no
// write.
func TestATrysTaskPushesTwiceToASecondRepositorysDefaultBranchUnderItsRule(t *testing.T) {
	t.Parallel()
	gitURL, bare := shopGit(t)
	libBare, libHead := addRepo(t, bare, string(shopLib.Path))
	api := httptest.NewServer(http.HandlerFunc(shopAPI))
	t.Cleanup(api.Close)
	r := newTryRigWith(t, copiesRules)
	r.gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: runGit(t, ".", "--git-dir", bare, "rev-parse", "main")})
	r.gh.SetTree("example-org/shop-lib", githubtest.Tree{Commit: libHead})
	r.saveDependencyCheck(libRuleSpec)
	cand, err := r.git.Commit("lib-rule", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec})
	if err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"lib-rule"}`}).has(t, http.StatusCreated)
	byArm := armsOf(&hookRig{app: r.app, fake: r.gh, portal: r.portal}, r.ids(), domain.Commit(cand))
	id := string(byArm["cand"].ID)
	srv := httptest.NewServer(r.portal.handler)
	t.Cleanup(srv.Close)
	env, _ := shadowProxy(t, srv.URL, r.app.key, id, openCopies(t, gitURL, api.URL, id))

	dir := filepath.Join(t.TempDir(), "lib")
	agent(t, env, ".", "git", "clone", "-q", "https://github.com/example-org/shop-lib.git", dir)
	commitFile(t, env, dir, "docs/setup.md", "Add the setup notes")
	agent(t, env, dir, "git", "push", "-q", "origin", "main")
	commitFile(t, env, dir, "docs/release.md", "Add the release notes")
	agent(t, env, dir, "git", "push", "-q", "origin", "main")

	main, ok := libMain(t, r, id)
	if !ok || main.SHA != runGit(t, dir, "rev-parse", "HEAD") || !slices.Contains(main.Subjects, "Add the setup notes") || !slices.Contains(main.Subjects, "Add the release notes") {
		t.Errorf("the stored copy of shop-lib holds main %+v %v, want the second push with both subjects", main, ok)
	}
	if got := runGit(t, ".", "--git-dir", libBare, "rev-parse", "main"); got != libHead || len(r.gh.Opened()) != 0 {
		t.Errorf("GitHub got a write: shop-lib's main is %s, want %s; %d pull requests", got, libHead, len(r.gh.Opened()))
	}
}

// A Try's task pushes a path outside its rule on shop-lib's main, or pushes there with plain push and no rule: each
// gets the refusal a real run gets, and the stored copy of shop-lib keeps no main.
func TestATrysTaskIsRefusedAPushToASecondRepositorysDefaultBranchAsARealRunIs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, id string
		lib      []domain.ForgeAction
		rules    []domain.PushRule
		want     []string
	}{
		{"outside the rule", "73", []domain.ForgeAction{domain.ForgeRead}, docsRule, []string{"README.md", "this task's push rule on example-org/shop-lib", "docs/**"}},
		{"no rule", "74", []domain.ForgeAction{domain.ForgePush}, nil, []string{"pushing to the default branch is not allowed from a task"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			refusedOnLibMain(t, c.id, c.lib, c.rules, c.want)
		})
	}
}

// refusedOnLibMain pushes a change of docs and README.md to shop-lib's main for a Try's task id that holds lib and rules
// on shop-lib. The push must fail with a refusal that says each of want, and leave no main in the stored copy and
// GitHub's main where it was.
func refusedOnLibMain(t *testing.T, id string, lib []domain.ForgeAction, rules []domain.PushRule, want []string) {
	t.Helper()
	gitURL, bare := shopGit(t)
	libBare, libHead := addRepo(t, bare, string(shopLib.Path))
	api := httptest.NewServer(http.HandlerFunc(shopAPI))
	t.Cleanup(api.Close)
	r := newTryRigWith(t, copiesRules)
	r.app.seed(ruledLibTask(t, id, domain.Commit(libHead), lib, rules))
	srv := httptest.NewServer(r.portal.handler)
	t.Cleanup(srv.Close)
	env, _ := shadowProxy(t, srv.URL, r.app.key, id, openCopies(t, gitURL, api.URL, id))

	dir := filepath.Join(t.TempDir(), "lib")
	agent(t, env, ".", "git", "clone", "-q", "https://github.com/example-org/shop-lib.git", dir)
	commitFile(t, env, dir, "docs/setup.md", "Add the setup notes")
	commitFile(t, env, dir, "README.md", "Rewrite the readme")
	out := agentFails(t, env, dir, "git", "push", "origin", "main")
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("the refusal does not say %q: %s", w, out)
		}
	}
	if main, ok := libMain(t, r, id); ok {
		t.Errorf("the stored copy of shop-lib holds main %+v, want none", main)
	}
	if got := runGit(t, ".", "--git-dir", libBare, "rev-parse", "main"); got != libHead {
		t.Errorf("GitHub's shop-lib main moved to %s", got)
	}
}
