package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

const (
	shopID = "github.com/example-org/shop-web"
	docsID = "github.com/example-org/docs-site"
)

// menuApp is a portal whose app is installed on repos, with people who sign in through the fake forge.
func menuApp(t *testing.T, repos ...string) (*app, *githubtest.Fake) {
	t.Helper()
	gh := githubtest.NewForTest(t)
	gh.AddInstallation("example-org", false, repos...)
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	dsn := pgtest.SchemaDSN(t)
	newAppOn(t, dsn).setApp(key).do(put("Mia", 0, appDoc(gh.URL()))).has(t, http.StatusOK)
	secret, _ := base64.StdEncoding.DecodeString(testKeyB64)
	clk := &testClock{t: time.Date(2026, 11, 30, 12, 40, 0, 0, time.UTC)}
	cfg := config{listen: "127.0.0.1:0", database: dsn, orgName: "example-org", userHeader: userHeader, secretKey: secret}
	cfg.signIn = signInConfig{mode: signInGitHub, clock: clk.Now, owner: "github.com/9", github: github.IdentityConfig{
		ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: gh.URL(),
	}}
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
	return &app{t: t, handler: p.handler, dsn: dsn, key: cfg.secretKey, close: closeOnce}, gh
}

func menuUser(t *testing.T, a *app, gh *githubtest.Fake, u githubtest.User) *browser {
	t.Helper()
	gh.SignInAs(u)
	b := newBrowser(t, a)
	if w := b.signIn("/tasks"); w.Code != http.StatusFound {
		t.Fatalf("%s signs in: %d %s", u.Login, w.Code, w.Body.String())
	}
	return b
}

func fragment(path string) req {
	return req{method: http.MethodGet, path: path, headers: map[string]string{"HX-Request": "true"}}
}

func pickQuery(q string) string { return url.Values{"q": {q}}.Encode() }

// pickedEnd follows the name of the picked repository on the picker's button.
const pickedEnd = `</span> <svg class="os-icon os-search-select-chevron"`

func manyRepos(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("example-org/svc-%03d", i)
	}
	return out
}

func TestTheRepositoryMenuSearchesTheInstalledListAndSaysHowManyItHolds(t *testing.T) {
	t.Parallel()
	repos := manyRepos(880)
	a, gh := menuApp(t, repos...)
	b := menuUser(t, a, gh, githubtest.User{ID: 3001, Login: "ana", Name: "Ana Example", Repositories: repos})
	page := b.call(get("", "/tasks"))
	page.has(t, http.StatusOK, "example-org/svc-000"+pickedEnd, `popovertarget="rpop"`)
	box := page.body[strings.Index(page.body, `id="newtask"`):]
	if box = box[:strings.Index(box, "</form>")]; strings.Contains(box, "svc-500") {
		t.Errorf("the task box holds the whole list: %d bytes", len(box))
	}

	open := b.call(fragment("/api/repositories/pick"))
	open.has(t, http.StatusOK, `placeholder="Search 880 repositories"`, "Showing 60 of 880. Type to narrow.", "example-org/svc-059")
	open.lacks(t, "example-org/svc-060")
	if n := strings.Count(open.body, `role="option"`); n != 60 {
		t.Errorf("the menu lists %d repositories, want 60", n)
	}

	found := b.call(fragment("/api/repositories/pick/list?" + pickQuery("SVC-87")))
	found.has(t, http.StatusOK, "example-org/svc-870", "example-org/svc-879")
	found.lacks(t, "example-org/svc-100", "Showing")
	b.call(fragment("/api/repositories/pick/list?"+pickQuery("zzz"))).has(t, http.StatusOK, "No repository matches.")
}

func TestAReadOnlyRepositoryIsListedAndStartIsReplacedByWhy(t *testing.T) {
	t.Parallel()
	a, gh := menuApp(t, "example-org/shop-web", "example-org/docs-site")
	b := menuUser(t, a, gh, ben)
	list := b.call(fragment("/api/repositories/pick/list?" + pickQuery("shop")))
	list.has(t, http.StatusOK, "example-org/shop-web", "read only")

	read := b.call(fragment("/api/repositories/pick?repository=" + shopID))
	read.has(t, http.StatusOK, "example-org/shop-web"+pickedEnd, "You can read example-org/shop-web but not push to it, so you cannot start tasks on it.", "Ask an owner for write access.", `hx-swap-oob="true"`)
	read.lacks(t, ">Start</button>")

	push := b.call(fragment("/api/repositories/pick?repository=" + docsID))
	push.has(t, http.StatusOK, `<input type="hidden" name="repository" value="`+docsID+`"`, ">Start</button>")
	push.lacks(t, "cannot start tasks on it")
}

func TestARepositoryTheAppIsNotInstalledOnSaysSoWithTheInstallLink(t *testing.T) {
	t.Parallel()
	a, gh := menuApp(t, "example-org/shop-web")
	b := menuUser(t, a, gh, githubtest.User{ID: 3001, Login: "ana", Name: "Ana Example", Repositories: []string{"example-org/shop-web"}})
	b.call(fragment("/api/repositories/pick/list?"+pickQuery("example-org/other"))).has(t, http.StatusOK,
		"The app is not installed on example-org/other. An organisation owner can add it.",
		`href="https://github.com/organizations/example-org/settings/installations"`, "Open the install screen on GitHub")
	listed := b.call(fragment("/api/repositories/pick/list?" + pickQuery("example-org/shop-web")))
	listed.has(t, http.StatusOK, "example-org/shop-web")
	listed.lacks(t, "is not installed")
}

func TestTheTaskBoxOpensOnThePersonsLastRepository(t *testing.T) {
	t.Parallel()
	a, gh := menuApp(t, "example-org/shop-web", "example-org/docs-site")
	b := menuUser(t, a, gh, githubtest.User{ID: 3001, Login: "ana", Name: "Ana Example", Repositories: []string{"example-org/shop-web", "example-org/docs-site"}})
	fresh := b.call(get("", "/tasks"))
	fresh.has(t, http.StatusOK, `name="repository" value="`+shopID+`"`, "example-org/shop-web"+pickedEnd)

	for _, repo := range []string{"example-org/shop-web", "example-org/docs-site"} {
		start := req{method: http.MethodPost, path: "/api/tasks", form: url.Values{"repository": {repo}, "prompt": {"Look at " + repo}}, headers: map[string]string{"HX-Request": "true"}}
		b.call(start).has(t, http.StatusOK, `value="github.com/`+repo+`"`, repo+""+pickedEnd)
	}
	last := b.call(get("", "/tasks"))
	last.has(t, http.StatusOK, `name="repository" value="`+docsID+`"`, "example-org/docs-site"+pickedEnd, ">Start</button>")
	last.lacks(t, "shop-web"+pickedEnd)
	other := menuUser(t, a, gh, githubtest.User{ID: 3003, Login: "eli", Name: "Eli Example", Repositories: []string{"example-org/shop-web"}})
	theirs := other.call(get("", "/tasks"))
	theirs.has(t, http.StatusOK, "example-org/shop-web"+pickedEnd)
	theirs.lacks(t, "docs-site"+pickedEnd)
}
