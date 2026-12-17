package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

func pushBody(ref, repo string) string {
	b, _ := json.Marshal(map[string]any{"ref": ref, "repository": map[string]any{"full_name": repo}})
	return string(b)
}

// TestAPushWebhookRefreshesThePortalsHomeWithAReadTokenForThatRepository drives a whole portal: its App is in
// the settings, its home is a repository on a git server, and GitHub's push webhook is what tells it to fetch.
func TestAPushWebhookRefreshesThePortalsHomeWithAReadTokenForThatRepository(t *testing.T) {
	t.Parallel()
	fake := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, "fake-token-4242")
	if _, err := git.Commit("main", map[string]string{"tasks/a.yaml": spec("alpha")}); err != nil {
		t.Fatal(err)
	}
	a := newApp(t, func(c *config) { c.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()} })
	specs := func() string { return a.do(get("Mia", "/api/task-specs")).body }

	eventually(t, "the reason there is no App", func() bool { return strings.Contains(specs(), "the settings hold no GitHub App") })
	a.do(get("Mia", "/tasks?spec=organisation+home")).has(t, http.StatusOK, "the settings hold no GitHub App")
	a.setApp(key)
	a.do(put("Mia", 0, appDoc(fake.URL()))).has(t, http.StatusOK)

	a.do(signed("push", "d-1", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "the first spec", func() bool { return strings.Contains(specs(), `"name":"alpha"`) })

	pushed, err := git.Commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), "repos/github.com/example-org/shop-web/run-locally/SKILL.md": shopNotes})
	if err != nil {
		t.Fatal(err)
	}
	a.do(signed("push", "d-2", pushBody("refs/heads/main", "example-org/team-home"), hookSecret)).has(t, http.StatusAccepted)
	eventually(t, "the pushed home", homeReadAt(a, pushed))

	for _, tr := range fake.TokenRequests() {
		want := githubtest.TokenRequest{Installation: "4242", Repositories: []string{"team-home"}, Permissions: map[string]string{"contents": "read"}}
		if !reflect.DeepEqual(tr, want) {
			t.Errorf("a token was asked for as %+v, want %+v", tr, want)
		}
	}
	if len(fake.TokenRequests()) == 0 {
		t.Fatal("no token was minted")
	}
}

// homeReadAt is true once the portal reads shop-web's part of the organisation home at commit.
func homeReadAt(a *app, commit string) func() bool {
	return func() bool {
		return strings.Contains(a.do(get("Mia", "/api/repositories/github.com/example-org/shop-web")).body, `"home_commit":"`+commit+`"`)
	}
}

func TestATaskStartedFromAFetchedSpecRecordsTheHomeCommitAndTheRunPageShowsIt(t *testing.T) {
	t.Parallel()
	fake := githubtest.NewForTest(t)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, "fake-token-4242")
	commit, err := git.Commit("main", map[string]string{"tasks/pr-evidence.yaml": evidenceSpec})
	if err != nil {
		t.Fatal(err)
	}
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	a := newApp(t, func(c *config) {
		c.home = homeConfig{repo: homeRepoName, every: 20 * time.Millisecond, gitBase: git.URL()}
	})
	a.setApp(key)
	a.do(put("Mia", 0, appDoc(fake.URL()))).has(t, http.StatusOK)
	eventually(t, "the spec", func() bool { return strings.Contains(a.do(get("Mia", "/api/task-specs")).body, `"name":"PR evidence"`) })

	a.do(signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)).has(t, http.StatusAccepted)
	_, db := a.tasks()
	got, err := db.Load(context.Background(), "1")
	if err != nil || got.Spec == nil || string(got.HomeCommit) != commit {
		t.Fatalf("task %+v, %v; want home commit %s", got, err, commit)
	}
	a.do(get("Mia", "/tasks/1")).has(t, http.StatusOK, "PR evidence at "+got.HomeCommit.Short())
}
