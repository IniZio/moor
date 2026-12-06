package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	prSpecFile = "tasks/pr-evidence.yaml"
	tryPath    = "/api/home/try"
	depTried   = "name: Dependency check\nrepositories:\n  - example-org/shop-web\non:\n  schedule:\n    - cron: \"0 6 * * 1\"\nprompt: Try the majors on ${{ event.repository.full_name }} too.\n"
	prTried    = "name: PR evidence\non:\n  pull_request:\n    types: [opened]\nprompt: Show the draft evidence for ${{ event.pull_request.html_url }}.\n"
)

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
		seedSettingsFile: writeSeed(t, appDoc(gh.URL(), key)+settings), publicURL: "https://portal.example.test",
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

func tryForm(path, text, input string) req {
	return hx(req{method: http.MethodPost, path: tryPath, form: url.Values{"path": {path}, "text": {text}, "input": {input}}})
}

// ids lists the tasks as Mia sees them, who pushes to every repository here.
func (r *tryRig) ids() []string {
	r.t.Helper()
	return strings.Fields(r.as(homeWriter).ids())
}

func (r *tryRig) only() domain.Task {
	r.t.Helper()
	ids := r.ids()
	if len(ids) != 1 {
		r.t.Fatalf("tasks %v, want one", ids)
	}
	return (&hookRig{app: r.app}).load(ids[0])
}

func TestTryRunsTheEditedTextOnceAsADraftAndSavesNothing(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	mia := r.as(homeWriter)
	mia.call(get("", editorPath)).has(t, http.StatusOK, "Try on", `hx-post="/api/home/try"`, "Try runs this text once and saves nothing.")

	tried := mia.call(tryForm(depFile, depTried, "example-org/shop-web"))
	tried.has(t, http.StatusOK, "Tried as", `href="/tasks/1"`, "#1", "on example-org/shop-web", "Nothing is saved.")

	got := r.only()
	if got.DraftOf != "Dependency check" || got.Prompt != "Try the majors on example-org/shop-web too." || got.Spec == nil || got.Spec.File != depFile {
		t.Errorf("the draft task = %+v", got)
	}
	if got.StartedBy.Kind() == domain.PersonEvent || got.StartedBy == "" {
		t.Errorf("started by %q, want the person who tried it", got.StartedBy)
	}
	if w := r.gh.Written(); len(w) != 0 {
		t.Fatalf("Try wrote %+v to the home", w)
	}
	if text, _ := r.gh.BranchFile(homePath, "main", depFile); text != dependencySpec {
		t.Errorf("main holds %q after a Try", text)
	}
	mia.call(get("", "/tasks?spec=Dependency+check")).has(t, http.StatusOK, "Check the dependencies.")
	mia.call(get("", "/tasks")).has(t, http.StatusOK, `<span class="tag draft">draft</span> of <b>Dependency check</b>`)
	mia.call(get("", "/tasks/1")).has(t, http.StatusOK, "draft of Dependency check")
}

func TestADraftOfAPullRequestSpecAsksForALinkAndPostsNoComment(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	mia := r.as(homeWriter)
	mia.call(get("", "/home/edit/"+prSpecFile)).has(t, http.StatusOK, "Pull request link")
	mia.call(tryForm(prSpecFile, prTried, "example-org/shop-web")).has(t, http.StatusUnprocessableEntity, "Paste a pull request link")

	mia.call(tryForm(prSpecFile, prTried, prLink)).has(t, http.StatusOK, "Tried as")
	got := r.only()
	if got.DraftOf != "PR evidence" || got.Prompt != "Show the draft evidence for "+prLink+"." || got.Event == nil || got.Event.Group != "example-org/shop-web#90" {
		t.Fatalf("the draft task = %+v", got)
	}
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	h.running(string(got.ID))
	if err := h.publish(string(got.ID), "d1", "Five of five flows passed."); err != nil {
		t.Fatal(err)
	}
	if done := h.load(string(got.ID)); done.State != domain.Done {
		t.Errorf("the draft is %s after its result", done.State)
	}
	if c := r.gh.Comments(); len(c) != 0 {
		t.Errorf("a draft posted %+v", c)
	}
}

func TestAReadOnlyPersonCannotTryOnThatRepository(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	ben := r.as(tryReader)
	ben.call(tryForm(depFile, depTried, "example-org/shop-web")).has(t, http.StatusForbidden, "You can read example-org/shop-web but not push to it, so you cannot start tasks on it.")
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after a refused Try", ids)
	}
}

func TestTryRefusesTextThatIsNoTaskSpec(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	mia := r.as(homeWriter)
	mia.call(tryForm(depFile, "name: Dependency check\n", "example-org/shop-web")).has(t, http.StatusUnprocessableEntity, "not a task spec")
	if ids := r.ids(); len(ids) != 0 {
		t.Errorf("tasks %v after a refused Try", ids)
	}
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
