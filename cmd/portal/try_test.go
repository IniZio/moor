package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

const prSpecFile = "tasks/pr-evidence.yaml"

// tryReader pushes to the home but only reads shop-web.
var tryReader = githubtest.User{ID: 1003, Login: "ben", Name: "Ben Example", Repositories: []string{homePath}, ReadOnly: []string{"example-org/shop-web"}}

// tryRig is the editor's portal kept whole, so a test can publish a draft's result and see what it answers.
type tryRig struct {
	*editRig
	portal *portal
	git    *githometest.Server
	cfg    config
}

func newTryRig(t *testing.T) *tryRig { t.Helper(); return newTryRigWith(t, "") }

// newTryRigWith is newTryRig with more settings after the App's, and the portal's config changed by opts.
func newTryRigWith(t *testing.T, settings string, opts ...func(*config)) *tryRig {
	t.Helper()
	gh := githubtest.NewForTest(t)
	gh.AddInstallation("example-org", false, "example-org/shop-web", "example-org/shop-lib")
	gh.SetTree("example-org/shop-web", githubtest.Tree{Commit: shopHead})
	gh.AddPullRequest(githubtest.PullRequest{Repo: "example-org/shop-web", Number: 90, Title: "Add search to the shop", Author: "ana", SHA: "5f0e2b19c4d7", Branch: "search"})
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	git := githometest.New(t, homePath, githubtest.TokenFor("4242", []string{"team-home"}))
	files := map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec}
	if _, err := git.Commit("main", files); err != nil {
		t.Fatal(err)
	}
	for f, text := range files {
		gh.SetBranchFile(homePath, "main", f, text)
	}
	secret, _ := base64.StdEncoding.DecodeString(testKeyB64)
	cfg := config{
		listen: "127.0.0.1:0", database: pgtest.SchemaDSN(t), userHeader: userHeader, orgName: "example-org", secretKey: secret,
		seedSettingsFile: writeSeed(t, appSeed(gh.URL(), key)+settings), publicURL: "https://portal.example.test",
	}
	cfg.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()}
	cfg.signIn = signInConfig{mode: signInGitHub, owner: "github.com/9", github: github.IdentityConfig{
		ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: gh.URL(),
	}}
	if err := cfg.signIn.check(); err != nil {
		t.Fatal(err)
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	p, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	closeOnce := sync.OnceFunc(p.close)
	t.Cleanup(closeOnce)
	p.repos.Refresh(context.Background())
	r := &tryRig{editRig: &editRig{t: t, gh: gh, app: &app{t: t, handler: p.handler, dsn: cfg.database, key: secret, close: closeOnce}}, portal: p, git: git, cfg: cfg}
	list := func() reply { return r.as(homeWriter).call(get("", "/api/task-specs")) }
	if cfg.signIn.mode == signInHeader {
		list = func() reply { return r.app.do(get(homeWriter.Login, "/api/task-specs")) }
	}
	eventually(t, "the home's first fetch", func() bool { return strings.Contains(list().body, `"name":"PR evidence"`) })
	return r
}

// ids lists the tasks as Mia sees them, who pushes to every repository here.
func (r *tryRig) ids() []string {
	r.t.Helper()
	return strings.Fields(r.as(homeWriter).ids())
}

func TestRunStartsAScheduleOnlySpecByHand(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{depFile: dependencySpec})
	res := r.do(req{method: http.MethodPost, path: "/api/task-specs/Dependency%20check/run", person: "Ken", json: true, body: `{"input":"example-org/shop-web"}`})
	res.has(t, http.StatusOK)
	ids := r.taskIDs()
	if len(ids) != 1 {
		t.Fatalf("tasks %v after the Run", ids)
	}
	if got := r.load(ids[0]); got.StartedBy != "Ken" || got.Prompt != "Check the dependencies." || got.DraftOf != "" {
		t.Errorf("the Run task = %+v", got)
	}
}
