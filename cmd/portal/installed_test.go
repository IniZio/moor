package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

const notInstalledTail = " is not a repository the app is installed on. An organisation owner can add it by installing the app there."

func TestARepositoryTheAppIsInstalledOnStartsTasksThoughSettingsDoNotListIt(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.allow("example-org/shop-api")
	r.do(startJSON("Mia", "example-org/shop-api", "go")).has(t, http.StatusCreated, `"path":"example-org/shop-api"`)
	r.fake.AddPullRequest(githubtest.PullRequest{Repo: "example-org/shop-api", Number: 90, Title: "Add search to the API", Author: "ana", SHA: "7a1c9e03b2d4", Branch: "search"})
	if got := r.hookOn("example-org/shop-api", "d-1", "opened", "7a1c9e03b2d4"); len(got.Tasks) == 0 {
		t.Fatalf("a pull request on an installed repository started nothing: %+v", got)
	}
}

func TestARepositorySettingsListButTheAppIsNotInstalledOnIsRefused(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.setApp(r.appKey)
	r.do(put("Mia", r.current().Version, appDoc(r.fake.URL()))).has(t, http.StatusOK)
	r.do(startJSON("Mia", "example-org/legacy", "go")).has(t, http.StatusUnprocessableEntity, "example-org/legacy"+notInstalledTail)
	got := r.hookOn("example-org/legacy", "d-1", "opened", "5f0e2b19c4d7")
	if len(got.Tasks) != 0 || got.Outcome != "ignored: example-org/legacy"+notInstalledTail {
		t.Fatalf("a pull request on a repository the app is not on: %+v", got)
	}
}

func TestAForgeThatFailsAfterAGoodListKeepsTheMenusAndSaysHowOldTheListIs(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	shop := `name="repository" value="github.com/example-org/shop-web"`
	r.do(get("Mia", "/tasks")).has(t, http.StatusOK, shop)
	r.fake.FailListing(http.StatusTooManyRequests, "API rate limit exceeded")
	r.portal.repos.Refresh(context.Background())
	stale := "The repository list is under a minute old: GitHub rate-limited moor and asked it to wait 60 minutes. moor fetches the list again by itself."
	r.do(get("Mia", "/tasks")).has(t, http.StatusOK, shop, stale)
	r.do(get("Mia", "/repositories")).has(t, http.StatusOK, stale)
	if got := r.hook("d-1", "opened", "5f0e2b19c4d7"); len(got.Tasks) == 0 {
		t.Fatalf("a pull request on the last good list started nothing: %+v", got)
	}
}

func TestAForgeThatFailsFromTheStartSaysThereIsNoListAndDropsNoDelivery(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome())
	r.fake.FailListing(http.StatusUnauthorized, "Bad credentials")
	none := "There is no repository list yet: GitHub refused the sign-in of the GitHub App. Check its App id and private key in Connections."
	r.do(get("Mia", "/tasks")).has(t, http.StatusOK, none)
	r.do(get("Mia", "/repositories")).has(t, http.StatusOK, none)
	r.do(startJSON("Mia", "example-org/shop-web", "go")).has(t, http.StatusUnprocessableEntity, none)
	r.do(signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)).has(t, http.StatusInternalServerError, "send it again")
}

func TestARepositoryTheAppIsNewlyInstalledOnIsBuiltOnceOnEachMachine(t *testing.T) {
	t.Parallel()
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	for _, repo := range []string{"example-org/shop-web", "example-org/docs", "example-org/blog"} {
		fake.SetTree(repo, githubtest.Tree{Commit: shopHead, Files: map[string]string{"package-lock.json": "b1"}})
	}
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withHome(writeHome(t, nil)))
	p.setApp(key)
	p.do(put("Mia", 0, appDoc(fake.URL()))).has(t, http.StatusOK)
	saveSpecs(t, p, map[domain.Repo]string{docsRepo: "setup: make setup\n", {Host: "github.com", Path: "example-org/blog"}: "setup: make setup\n"})
	m := enrol(t, p, "host-a")
	m.host.warmOutput = "all set"
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	p.do(get("Mia", "/tasks")).has(t, http.StatusOK)

	fake.AddInstallation("example-org", false, "example-org/docs")
	p.do(signed("installation_repositories", "d-1", "{}", hookSecret)).has(t, http.StatusAccepted, "installation change noted")
	eventually(t, "docs built", func() bool { return warmRowsOf(t, p, "example-org/docs") == 1 })
	fake.AddInstallation("example-org", false, "example-org/blog")
	p.do(signed("installation", "d-2", "{}", hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "blog built", func() bool { return warmRowsOf(t, p, "example-org/blog") == 1 })
	if n := warmRowsOf(t, p, "example-org/docs"); n != 1 {
		t.Errorf("docs has %d warm states after the same list came twice, want 1", n)
	}
}

func warmRowsOf(t *testing.T, p *replica, path string) int {
	t.Helper()
	_, db := p.tasks()
	rows, err := db.AllWarm(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, w := range rows {
		if strings.EqualFold(string(w.Repo.Path), path) && w.Repo.Host == domain.DefaultRepoHost {
			n++
		}
	}
	return n
}
