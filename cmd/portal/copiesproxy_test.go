package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// copiesRules are shadowRules with reads of the repositories a task's row names besides its own.
const copiesRules = "rules:\n" +
	"  github-git:\n    hosts: [github.com]\n    credential: github\n    inject: {basic_user: x-access-token}\n" +
	"    allow: [\"GET|POST /{repo}.git/**\", \"GET /{allowed}.git/info/refs\", \"POST /{allowed}.git/git-upload-pack\"]\n" +
	"  github-api:\n    hosts: [api.github.com]\n    credential: github\n    inject: {header: Authorization, form: \"token {secret}\"}\n" +
	"    allow: [\"GET /repos/{repo}/**\", \"GET /repos/{allowed}/**\", \"POST /repos/{repo}/**\", \"POST /graphql\"]\n    graphql_mutations: [createPullRequest]\n"

// addRepo puts a repository named path, with one commit on main, beside the bare repository the git server of shopGit
// serves, and gives its folder and that commit.
func addRepo(t *testing.T, beside, path string) (string, string) {
	t.Helper()
	src := t.TempDir()
	runGit(t, src, "init", "-q", "-b", "main")
	runGit(t, src, "commit", "-q", "--allow-empty", "-m", "lib")
	bare := filepath.Join(filepath.Dir(filepath.Dir(beside)), filepath.FromSlash(path)+".git")
	runGit(t, ".", "clone", "-q", "--bare", src, bare)
	return bare, runGit(t, src, "rev-parse", "HEAD")
}

// moveOn adds a commit to main of the bare repository, as GitHub moves on after a Try pinned it.
func moveOn(t *testing.T, bare string) string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "w")
	runGit(t, ".", "clone", "-q", bare, work)
	runGit(t, work, "commit", "-q", "--allow-empty", "-m", "moved on")
	runGit(t, work, "push", "-q", "origin", "main")
	return runGit(t, work, "rev-parse", "HEAD")
}

// copiesTask is a task a Try measures on shop-web, with its own arm run, whose row gives actions on its own repository
// and, when lib is set, push on shop-lib pinned at lib.
func copiesTask(id string, own []domain.ForgeAction, lib domain.Commit) domain.Task {
	t := measured(id)
	t.ArmRun = domain.TaskID(id)
	t.Repos = []domain.TaskRepo{{Repo: t.Repo, Actions: own}}
	if lib != "" {
		t.Repos = append(t.Repos, domain.TaskRepo{Repo: shopLib, Actions: []domain.ForgeAction{domain.ForgePush}, Commit: lib})
	}
	return t
}

// A measured task whose row names shop-lib, pinned before GitHub moved on, clones shop-lib at the pinned commit through
// its Box egress proxy and pushes a branch to it. The branch lands in the stored copy of shop-lib, GitHub gets no
// write, and the task gets the note that the copy of shop-lib is ready.
func TestATrysTaskPushesToASecondRepositoryWhichStartsAtItsPinAndKeepsTheBranch(t *testing.T) {
	t.Parallel()
	gitURL, bare := shopGit(t)
	libBare, pinned := addRepo(t, bare, string(shopLib.Path))
	moved := moveOn(t, libBare)
	api := httptest.NewServer(http.HandlerFunc(shopAPI))
	t.Cleanup(api.Close)
	r := newTryRigWith(t, copiesRules)
	const id = "71"
	r.app.seed(copiesTask(id, []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}, domain.Commit(pinned)))
	srv := httptest.NewServer(r.portal.handler)
	t.Cleanup(srv.Close)
	env, _ := shadowProxy(t, srv.URL, r.app.key, id, openCopies(t, gitURL, api.URL, id))

	dir := filepath.Join(t.TempDir(), "lib")
	agent(t, env, ".", "git", "clone", "-q", "https://github.com/example-org/shop-lib.git", dir)
	if got := runGit(t, dir, "rev-parse", "HEAD"); got != pinned || got == moved {
		t.Errorf("shop-lib's main through the proxy is %s, want the pinned %s and not GitHub's %s", got, pinned, moved)
	}
	agent(t, env, dir, "git", "switch", "-q", "-c", "deps/lodash")
	agent(t, env, dir, "git", "commit", "-q", "--allow-empty", "-m", "Bump lodash")
	agent(t, env, dir, "git", "push", "-q", "origin", "deps/lodash")

	saved, _, err := r.app.store().LoadCopy(context.Background(), id, shopLib, 0)
	if err != nil || !slices.ContainsFunc(saved.Made.Branches, func(b domain.ShadowBranch) bool { return b.Name == "deps/lodash" }) {
		t.Errorf("the stored copy of shop-lib holds %+v %v, want the branch deps/lodash", saved.Made.Branches, err)
	}
	if got := runGit(t, ".", "--git-dir", libBare, "branch", "--list", "deps/*"); got != "" || len(r.gh.Opened()) != 0 {
		t.Errorf("GitHub got a write: branches %q, %d pull requests", got, len(r.gh.Opened()))
	}
	eventually(t, "the note of shop-lib's copy", func() bool {
		return slices.ContainsFunc(copyReadyNotes(t, r.app, id), func(n string) bool { return strings.HasPrefix(n, "copy of example-org/shop-lib ready in ") })
	})
}

// A measured task whose row gives no pull request access on its own repository is refused a pull request there with
// GitHub's 403, and the refusal is counted on the task.
func TestATrysTaskWithNoPullRequestAccessIsRefusedAPullRequestWithGitHubs403(t *testing.T) {
	t.Parallel()
	gitURL, _ := shopGit(t)
	api := httptest.NewServer(http.HandlerFunc(shopAPI))
	t.Cleanup(api.Close)
	r := newTryRigWith(t, copiesRules)
	const id = "72"
	r.app.seed(copiesTask(id, []domain.ForgeAction{domain.ForgePush}, ""))
	srv := httptest.NewServer(r.portal.handler)
	t.Cleanup(srv.Close)
	env, _ := shadowProxy(t, srv.URL, r.app.key, id, openCopies(t, gitURL, api.URL, id))

	out := agentFails(t, env, ".", "gh", "api", "-X", "POST", "repos/example-org/shop-web/pulls", "-f", "title=Bump lodash", "-f", "head=deps/lodash", "-f", "base=main")
	if !strings.Contains(out, "Resource not accessible by integration") || !strings.Contains(out, "HTTP 403") {
		t.Errorf("gh api printed %q, want GitHub's 403", out)
	}
	eventually(t, "the counted refusal", func() bool {
		list, err := r.app.store().BlockedRequests(context.Background(), id)
		return err == nil && slices.ContainsFunc(list, func(b domain.BlockedRequest) bool { return string(b.Reason) == string(domain.DenyForge) })
	})
	if len(r.gh.Opened()) != 0 {
		t.Errorf("GitHub opened %d pull requests, want none", len(r.gh.Opened()))
	}
}

// agentFails runs a command as agent does and gives its output, which must end in a failure.
func agentFails(t *testing.T, env []string, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("%s %v succeeded: %s", name, args, out)
	}
	return strings.TrimSpace(string(out))
}
