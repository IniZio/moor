package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

var (
	ana     = githubtest.User{ID: 3001, Login: "ana", Name: "Ana Example", Repositories: []string{"example-org/shop-web"}}
	ben     = githubtest.User{ID: 3002, Login: "ben", Name: "Ben Example", Repositories: []string{"example-org/docs-site"}, ReadOnly: []string{"example-org/shop-web"}}
	docs    = domain.Repo{Host: "github.com", Path: "example-org/docs-site"}
	legacy  = domain.Repo{Host: "github.com", Path: "example-org/legacy"}
	readBen = "You can read example-org/shop-web but not push to it, so you cannot start tasks on it."
)

type reachRig struct {
	*app
	gh  *githubtest.Fake
	clk *testClock
}

// reachApp: tasks 21 and 23 on shop-web, 22 on docs-site, 24 on legacy, which nobody here reaches. extra are further
// repositories the App is installed on.
func reachApp(t *testing.T, extra ...string) *reachRig { return reachAppWith(t, nil, extra...) }

// reachAppWith is reachApp with tune, when set, changing the portal's config first.
func reachAppWith(t *testing.T, tune func(*config), extra ...string) *reachRig {
	t.Helper()
	gh := githubtest.NewForTest(t)
	gh.AddInstallation("example-org", false, append([]string{"example-org/shop-web", "example-org/docs-site", "example-org/legacy"}, extra...)...)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	dsn := pgtest.SchemaDSN(t)
	setup := newAppOn(t, dsn)
	setup.setApp(key).do(put("Mia", 0, appDoc(gh.URL()))).has(t, http.StatusOK)
	setup.close()
	clk := &testClock{t: time.Date(2026, 11, 30, 12, 40, 0, 0, time.UTC)}
	secret, _ := base64.StdEncoding.DecodeString(testKeyB64)
	cfg := config{listen: "127.0.0.1:0", database: dsn, orgName: "example-org", userHeader: userHeader, secretKey: secret}
	cfg.signIn = signInConfig{mode: signInGitHub, clock: clk.Now, owner: "github.com/9", github: github.IdentityConfig{
		ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: gh.URL(),
	}}
	if tune != nil {
		tune(&cfg)
	}
	if err := cfg.signIn.check(); err != nil {
		t.Fatal(err)
	}
	p, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	closeOnce := sync.OnceFunc(p.close)
	t.Cleanup(closeOnce)
	p.repos.Refresh(context.Background())
	r := &reachRig{app: &app{t: t, handler: p.handler, dsn: dsn, key: cfg.secretKey, close: closeOnce}, gh: gh, clk: clk}
	r.seed(on(seeded("21", 1, domain.Running, "Kim"), shopWeb), on(seeded("22", 2, domain.Running, "Lee"), docs),
		on(seeded("23", 3, domain.Failed, "Kim"), shopWeb), on(seeded("24", 4, domain.Running, "Max"), legacy))
	return r
}

func on(t domain.Task, repo domain.Repo) domain.Task {
	t.Repo = repo
	return t
}

func (r *reachRig) as(u githubtest.User) *browser {
	r.t.Helper()
	r.gh.SignInAs(u)
	b := newBrowser(r.t, r.app)
	if w := b.signIn("/tasks"); w.Code != http.StatusFound {
		r.t.Fatalf("%s signs in: %d %s", u.Login, w.Code, w.Body.String())
	}
	return b
}

func (b *browser) call(r req) reply {
	b.t.Helper()
	var cookies []string
	for _, c := range b.cookies {
		cookies = append(cookies, c.Name+"="+c.Value)
	}
	if r.headers == nil {
		r.headers = map[string]string{}
	}
	r.headers["Cookie"] = strings.Join(cookies, "; ")
	return b.a.do(r)
}

func (b *browser) ids() string {
	b.t.Helper()
	w := b.call(req{method: http.MethodGet, path: "/api/tasks"})
	var out listed
	if err := json.Unmarshal([]byte(w.body), &out); err != nil {
		b.t.Fatalf("list: %d %s", w.code, w.body)
	}
	var ids []string
	for _, t := range out.Tasks {
		ids = append(ids, t.ID)
	}
	return strings.Join(ids, " ")
}

func TestEachPersonSeesExactlyTheTasksOfTheirRepositories(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a, b := r.as(ana), r.as(ben)
	if got := a.ids(); got != "23 21" {
		t.Errorf("ana sees %q, want 3 1", got)
	}
	if got := b.ids(); got != "23 22 21" {
		t.Errorf("ben sees %q, want 3 2 1", got)
	}
	page := a.call(get("", "/tasks"))
	page.has(t, http.StatusOK, "2 tasks", `mo-task-who">Kim</span>`)
	page.lacks(t, "example-org/docs-site", "example-org/legacy", `mo-task-who">Lee</span>`, `mo-task-who">Max</span>`)
	ben := b.call(get("", "/tasks"))
	ben.has(t, http.StatusOK, "3 tasks", `mo-task-who">Lee</span>`)
	ben.lacks(t, "example-org/legacy", `mo-task-who">Max</span>`)
}

func TestAReadOnlyPersonSeesTheTaskButNoControlAndIsRefusedWithTheSentence(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a, b := r.as(ana), r.as(ben)
	r.seedRun("28")
	r.play("28", row(t0.Add(40*time.Second), domain.KindBox, `{"state":"ready"}`))
	a.call(get("", "/tasks/28/agent")).has(t, http.StatusOK, ">Stop</button>", `id="tin-28"`)
	page := b.call(get("", "/tasks/28/agent"))
	page.has(t, http.StatusOK, readBen, `data-readonly="true"`)
	page.lacks(t, ">Stop</button>", ">End</button>", `id="tin-28"`)
	a.call(get("", "/tasks/28/box")).has(t, http.StatusOK, `id="boxterm-main"`)
	b.call(get("", "/tasks/28/box")).has(t, http.StatusSeeOther, `href="/tasks/28/agent"`)
	agent := b.call(get("", "/tasks/28/agent"))
	agent.lacks(t, `id="boxterm-main"`, `data-tab="box"`)
	b.call(get("", "/api/tasks/21/box-shell")).has(t, http.StatusForbidden, readBen)
	b.call(get("", "/tasks/23")).lacks(t, ">Re-run</button>")
	for _, path := range []string{"/api/tasks/21/stop", "/api/tasks/21/end", "/api/tasks/23/retry", "/api/tasks/21/input"} {
		b.call(req{method: http.MethodPost, path: path, json: true, body: `{"text":"go"}`}).has(t, http.StatusForbidden, readBen)
	}
	b.call(req{method: http.MethodPost, path: "/internal/tasks/21/boxes/web"}).has(t, http.StatusUnauthorized)
	b.call(startJSON("", "example-org/shop-web", "go")).has(t, http.StatusForbidden, readBen)
	b.call(startJSON("", "example-org/docs-site", "go")).has(t, http.StatusCreated)
	r.add(shopWeb)
	b.call(get("", "/repositories")).has(t, http.StatusOK, readBen)
	b.call(req{method: http.MethodPost, path: "/api/repositories/github.com/example-org/shop-web/build"}).has(t, http.StatusForbidden, readBen)
}

func TestATaskOutsideThePersonsRepositoriesIsNotFound(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	a.call(req{method: http.MethodGet, path: "/tasks/22", headers: map[string]string{"Accept": "text/html"}}).has(t, http.StatusNotFound, "This page does not exist.")
	for _, path := range []string{"/tasks/22/agent", "/api/tasks/22", "/api/tasks/22/events", "/api/tasks/22/terminal", "/api/tasks/22/box-shell", "/tasks/22/box", "/api/tasks/22/screen", "/results/22/1", "/tasks/24"} {
		a.call(get("", path)).has(t, http.StatusNotFound)
	}
	a.call(req{method: http.MethodPost, path: "/api/tasks/22/stop"}).has(t, http.StatusNotFound)
	a.call(get("", "/repositories/github.com/example-org/docs-site")).has(t, http.StatusNotFound)
	a.call(get("", "/repositories")).lacks(t, "docs-site", "legacy")
	a.call(startJSON("", "example-org/docs-site", "go")).has(t, http.StatusForbidden, "example-org/docs-site is not among the repositories you reach")
}

func TestTheTaskListStreamNeverTellsOfAnotherRepositorysTask(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	cookie := "__Host-moor_session=" + a.cookies["__Host-moor_session"].Value
	frames := streamOf(t, r.handler, "/api/tasks/events?since=none", map[string]string{"Cookie": cookie})
	first := next(t, frames)
	r.seed(on(seeded("25", 5, domain.Running, "Lee"), docs), on(seeded("26", 6, domain.Running, "Max"), legacy))
	select {
	case f := <-frames:
		t.Fatalf("a task on docs-site or legacy told ana's stream: %+v", f)
	case <-time.After(2500 * time.Millisecond):
	}
	r.seed(on(seeded("27", 7, domain.Running, "Kim"), shopWeb))
	if f := next(t, frames); f.typ != "tasks" || f.data == first.data {
		t.Fatalf("a task on shop-web told %+v after %+v", f, first)
	}
}

func TestWithTheForgeDownTheCachedSetServesAndStartStopsAfterAnHour(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	r.gh.FailRepositories(true)
	r.clk.add(11 * time.Minute)
	a.call(get("", "/tasks")).has(t, http.StatusOK, "GitHub did not answer. Your repositories as of 12:40.", "/tasks/21")
	a.call(startJSON("", "example-org/shop-web", "go")).has(t, http.StatusCreated)
	r.clk.add(50 * time.Minute)
	a.call(startJSON("", "example-org/shop-web", "go")).has(t, http.StatusForbidden, "GitHub has not answered since 12:40, so you cannot start tasks until it does.")
	r.gh.FailRepositories(false)
	r.clk.add(10 * time.Minute)
	a.call(startJSON("", "example-org/shop-web", "go")).has(t, http.StatusCreated)
}

func TestTheSetIsReadOnceWhenItIsDueEvenUnderConcurrency(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	before := r.gh.Count(http.MethodGet, "/user/installations/")
	r.clk.add(11 * time.Minute)
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { a.call(get("", "/api/me")) })
	}
	wg.Wait()
	if n := r.gh.Count(http.MethodGet, "/user/installations/") - before; n != 1 {
		t.Errorf("the forge was asked for the repositories %d times, want 1", n)
	}
}

func TestAnInstallationWebhookReadsTheSetAgain(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	wider := ana
	wider.Repositories = append([]string{"example-org/docs-site"}, ana.Repositories...)
	r.gh.AddUser(wider)
	if got := a.ids(); got != "23 21" {
		t.Fatalf("before the webhook ana sees %q", got)
	}
	r.do(signed("installation_repositories", "d-1", "{}", hookSecret)).has(t, http.StatusAccepted)
	if got := a.ids(); got != "23 22 21" {
		t.Errorf("after the webhook ana sees %q, want 3 2 1", got)
	}
}

func TestAnEmptySetEndsThePersonsSessions(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	r.gh.AddUser(githubtest.User{ID: ana.ID, Login: ana.Login, Name: ana.Name})
	r.clk.add(11 * time.Minute)
	if code, _ := a.me(); code != http.StatusUnauthorized {
		t.Fatalf("with no repository ana got %d", code)
	}
	if n := rows(t, r.app, "SELECT count(*) FROM sign_in_sessions"); n != 0 {
		t.Errorf("%d sessions outlived the empty set", n)
	}
}

func TestWithTheHeaderEveryoneSeesEveryTask(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.seed(on(seeded("21", 1, domain.Running, "Kim"), shopWeb), on(seeded("22", 2, domain.Running, "Max"), legacy))
	if got := a.ids(""); got != "22 21" {
		t.Errorf("the header person sees %q, want 2 1", got)
	}
	a.do(get("Mia", "/tasks/22")).has(t, http.StatusOK, ">Stop</button>")
}

func TestAReadOnlyPersonSeesNoAllowOnABlockedRequest(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a, b := r.as(ana), r.as(ben)
	report := `{"task":"21","host":"fonts.example.com","port":443,"method":"GET","path":"/css","entry":"GET /css","reason":"host_not_allowed"}`
	r.do(asProxy(http.MethodPost, "/internal/blocked", newTokens(r.key).mint("21", domain.BoxProxy), report)).has(t, http.StatusNoContent)
	a.call(get("", "/tasks/21")).has(t, http.StatusOK, "fonts.example.com", ">Allow<svg class=\"os-icon\" aria-hidden=\"true\" data-glyph=\"chevron-down\">")
	page := b.call(get("", "/tasks/21"))
	page.has(t, http.StatusOK, "fonts.example.com")
	page.lacks(t, ">Allow<svg class=\"os-icon\" aria-hidden=\"true\" data-glyph=\"chevron-down\">", ">Dismiss</button>")
	if n := strings.Count(page.body, readBen); n != 1 {
		t.Errorf("the page says once why ben cannot allow them: the sentence shows %d times", n)
	}
}
