package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// mapFile is a file only the candidate's branch of the home repository holds.
const mapFile = "maps/checkout.md"

var teamHome = domain.Repo{Host: "github.com", Path: homePath}

// A Try whose candidate home ref is a branch of the home repository, whose commit is on no default branch, plays the
// project map of that branch: a clone of the home repository through the candidate arm's proxy has the branch's file on
// its default branch, a clone through the baseline arm's proxy does not, and GitHub's default branch, which has moved on
// since, is in neither.
func TestATrysArmsCloneTheHomeRepositoryAtTheirOwnHomeCommitNotAtItsDefaultBranchHead(t *testing.T) {
	t.Parallel()
	gitURL, shopBare := shopGit(t)
	api := httptest.NewServer(http.HandlerFunc(shopAPI))
	t.Cleanup(api.Close)
	r := newTryRigWith(t, copiesRules)
	cand, base := holdHome(t, r, shopBare)

	body, _ := json.Marshal(map[string]any{"spec": "Dependency check", "cases": []string{"example-org/shop-web"}, "home_ref": "map-change", "base_ref": "map-base"})
	r.as(homeWriter).call(req{method: http.MethodPost, path: "/api/tries", json: true, body: string(body)}).has(t, http.StatusCreated)
	arms := r.byArm("1")
	srv := httptest.NewServer(r.portal.handler)
	t.Cleanup(srv.Close)
	for name, want := range map[string]struct {
		commit string
		mapped bool
	}{"cand": {cand, true}, "base": {base, false}} {
		tk := arms[name]
		if pin, named := pinOf(tk, teamHome); !named || string(pin) != want.commit || string(tk.HomeCommit) != want.commit {
			t.Errorf("the %s arm runs at home %s and pins the home repository at %q (named %v), want %s", name, tk.HomeCommit, pin, named, want.commit)
		}
		r.app.play(string(tk.ID), stateRow(t0, "queued", "starting", "slot"), stateRow(t0, "starting", "running", "up"))
		env, _ := shadowProxy(t, srv.URL, r.app.key, string(tk.ID), openCopies(t, gitURL, api.URL, string(tk.ID)))
		if got, mapped := cloneHome(t, env); got != want.commit || mapped != want.mapped {
			t.Errorf("a clone of the home repository in the %s arm is at %s with the branch's file %v, want %s with it %v", name, got, mapped, want.commit, want.mapped)
		}
	}
}

// holdHome gives the home repository two branches that each hold a commit, the candidate's, which adds mapFile, and the
// baseline's, and a default branch that holds a third. The git server the copies are made from, beside shopBare, holds all
// three, and GitHub's default branch is at the third. The saved task grants a read of the home repository. It gives the
// candidate's commit and the baseline's.
func holdHome(t *testing.T, r *tryRig, shopBare string) (string, string) {
	t.Helper()
	files := map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec}
	base, err := r.git.Commit("map-base", files)
	if err != nil {
		t.Fatal(err)
	}
	files[mapFile] = "The checkout flow starts at the cart.\n"
	cand, err := r.git.Commit("map-change", files)
	if err != nil {
		t.Fatal(err)
	}
	homeBare := filepath.Join(filepath.Dir(shopBare), "team-home.git")
	fetchCommits(t, r.git.URL()+"/"+homePath+".git", "fake-token-4242", homeBare, map[string]string{"main": base, "map-change": cand})
	third := runGit(t, ".", "--git-dir", homeBare, "commit-tree", base+"^{tree}", "-p", base, "-m", "GitHub moved on")
	runGit(t, ".", "--git-dir", homeBare, "update-ref", "refs/heads/main", third)
	r.gh.AddInstallation("example-org", false, "example-org/shop-web", "example-org/shop-lib", homePath)
	r.gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: runGit(t, ".", "--git-dir", shopBare, "rev-parse", "main")})
	r.gh.SetTree(homePath, githubtest.Tree{Commit: third})
	r.portal.repos.Refresh(context.Background())
	// The saved task reads the home repository too. The home holds no saved tasks, so both arms run this one.
	r.saveDependencyCheck(strings.Replace(dependencySpec, depGrant, depGrant+"    \""+homePath+"\": [read]\n", 1))

	return cand, base
}

// cloneHome clones the home repository as an agent does, through its proxy, and gives the commit it is at and whether it
// holds mapFile.
func cloneHome(t *testing.T, env []string) (string, bool) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "home")
	agent(t, env, ".", "git", "clone", "-q", "https://github.com/"+homePath+".git", dir)
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(mapFile)))
	return runGit(t, dir, "rev-parse", "HEAD"), err == nil
}

// fetchCommits makes the bare repository dir out of the commits of the repository at url, which asks for token as its
// password, by the branch each is kept on there. The server fetches no more than a commit at a time, as the portal asks.
func fetchCommits(t *testing.T, url, token, dir string, commits map[string]string) {
	t.Helper()
	repo, err := gogit.PlainInit(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := repo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{url}})
	if err != nil {
		t.Fatal(err)
	}
	for branch, commit := range commits {
		err := remote.Fetch(&gogit.FetchOptions{
			RefSpecs: []gitconfig.RefSpec{gitconfig.RefSpec(commit + ":refs/heads/" + branch)}, Depth: 1, Tags: gogit.NoTags,
			Auth: &githttp.BasicAuth{Username: "x-access-token", Password: token},
		})
		if err != nil {
			t.Fatalf("fetch %s of %s: %v", commit, url, err)
		}
	}
	runGit(t, ".", "--git-dir", dir, "symbolic-ref", "HEAD", "refs/heads/main")
}
