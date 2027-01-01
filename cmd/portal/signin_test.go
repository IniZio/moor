package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

var mia = githubtest.User{ID: 1001, Login: "mia", Name: "Mia Example", Repositories: []string{"example-org/shop-web"}}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// ownSignIn is a portal whose people sign in through the fake GitHub, on a clock the test moves.
func ownSignIn(t *testing.T, opts ...func(*config)) (*app, *githubtest.Fake, *testClock) {
	t.Helper()
	gh := githubtest.NewForTest(t)
	clk := &testClock{t: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)}
	a := newApp(t, func(c *config) {
		c.signIn = signInConfig{mode: signInGitHub, clock: clk.Now, github: github.IdentityConfig{
			ClientID: githubtest.ClientID, ClientSecret: githubtest.ClientSecret, WebURL: gh.URL(), APIBase: gh.URL(),
		}}
		if err := c.signIn.check(); err != nil {
			t.Fatal(err)
		}
		for _, opt := range opts {
			opt(c)
		}
	})
	return a, gh, clk
}

// browser keeps cookies across requests to the portal, as a browser does.
type browser struct {
	t       *testing.T
	a       *app
	cookies map[string]*http.Cookie
}

func newBrowser(t *testing.T, a *app) *browser {
	return &browser{t: t, a: a, cookies: map[string]*http.Cookie{}}
}

func (b *browser) do(method, target string, headers ...string) *httptest.ResponseRecorder {
	b.t.Helper()
	r := httptest.NewRequest(method, target, nil)
	r.Header.Set("Accept", "text/html")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.a.handler.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c
		}
	}
	return w
}

// authorize follows the portal to the fake GitHub, as a person who approves, and gives the callback it sends back to.
func (b *browser) authorize(start string) string {
	b.t.Helper()
	w := b.do(http.MethodGet, start)
	if w.Code != http.StatusFound {
		b.t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	return b.approve(w.Header().Get("Location"))
}

// approve answers the fake GitHub's authorize page, which gives a new code for its challenge each time.
func (b *browser) approve(authorizeURL string) string {
	b.t.Helper()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(authorizeURL)
	if err != nil {
		b.t.Fatal(err)
	}
	_ = resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || back.Query().Get("code") == "" {
		b.t.Fatalf("the fake GitHub answered %d to %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	return "/signin/callback?" + back.RawQuery
}

func (b *browser) signIn(ret string) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.do(http.MethodGet, b.authorize("/signin/start?"+url.Values{"return": {ret}}.Encode()))
}

func (b *browser) me() (int, map[string]string) {
	b.t.Helper()
	w := b.do(http.MethodGet, "/api/me")
	var out map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func rows(t *testing.T, a *app, query string) int {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), a.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var n int
	if err := conn.QueryRow(context.Background(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSignInEndsOnThePageFirstAskedForWithASession(t *testing.T) {
	t.Parallel()
	a, gh, _ := ownSignIn(t)
	gh.SignInAs(mia)
	b := newBrowser(t, a)
	page := b.do(http.MethodGet, "/tasks?state=failed")
	if page.Code != http.StatusUnauthorized || !strings.Contains(page.Body.String(), "Sign in with GitHub") ||
		!strings.Contains(page.Body.String(), "moor gives a coding agent a job on one of your repositories and shows you the result.") ||
		!strings.Contains(page.Body.String(), "GitHub tells moor which repositories you can use.") {
		t.Fatalf("a signed-out visitor got %d %s", page.Code, page.Body.String())
	}
	start := "/signin/start?" + url.Values{"return": {"/tasks?state=failed"}}.Encode()
	if !strings.Contains(page.Body.String(), strings.ReplaceAll(start, "&", "&amp;")) {
		t.Fatalf("the sign-in action does not come back to the page: %s", page.Body.String())
	}
	done := b.do(http.MethodGet, b.authorize(start))
	if done.Code != http.StatusFound || done.Header().Get("Location") != "/tasks?state=failed" {
		t.Fatalf("callback answered %d to %q", done.Code, done.Header().Get("Location"))
	}
	c := b.cookies["__Host-moor_session"]
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("session cookie %+v", c)
	}
	if code, me := b.me(); code != http.StatusOK || me["id"] != "1001" || me["login"] != "mia" {
		t.Fatalf("/api/me: %d %v", code, me)
	}
	first := c.Value
	b.signIn("/")
	if b.cookies["__Host-moor_session"].Value == first {
		t.Error("a second sign-in kept the session id")
	}
}

func TestSignInRefusesAWrongOrReusedState(t *testing.T) {
	t.Parallel()
	a, gh, _ := ownSignIn(t)
	gh.SignInAs(mia)
	b := newBrowser(t, a)
	back := b.authorize("/signin/start")
	wrong := strings.Replace(back, "state=", "state=x", 1)
	if w := b.do(http.MethodGet, wrong); w.Code != http.StatusBadRequest || b.cookies["__Host-moor_session"] != nil {
		t.Fatalf("a wrong state answered %d", w.Code)
	}
	authorizeAt := b.do(http.MethodGet, "/signin/start").Header().Get("Location")
	state := b.cookies["__Host-moor_signin"]
	if w := b.do(http.MethodGet, b.approve(authorizeAt)); w.Code != http.StatusFound {
		t.Fatalf("sign-in answered %d", w.Code)
	}
	again := newBrowser(t, a)
	again.cookies[state.Name] = state
	if w := again.do(http.MethodGet, again.approve(authorizeAt)); w.Code != http.StatusBadRequest || again.cookies["__Host-moor_session"] != nil {
		t.Fatalf("a reused state answered %d", w.Code)
	}
}

func TestSignInWithoutTheStateCookieFails(t *testing.T) {
	t.Parallel()
	a, gh, _ := ownSignIn(t)
	gh.SignInAs(mia)
	b := newBrowser(t, a)
	back := b.authorize("/signin/start")
	delete(b.cookies, "__Host-moor_signin")
	if w := b.do(http.MethodGet, back); w.Code != http.StatusBadRequest || b.cookies["__Host-moor_session"] != nil {
		t.Fatalf("a callback without the state cookie answered %d", w.Code)
	}
}

func TestAForgedIdentityHeaderSignsNobodyIn(t *testing.T) {
	t.Parallel()
	a, _, _ := ownSignIn(t)
	b := newBrowser(t, a)
	for _, h := range []string{userHeader, "X-Forwarded-Email", "X-Forwarded-User"} {
		if code, _ := b.me(); code != http.StatusUnauthorized {
			t.Fatalf("no header: %d", code)
		}
		if w := b.do(http.MethodGet, "/api/me", h, "mia"); w.Code != http.StatusUnauthorized {
			t.Errorf("%s signed someone in: %d %s", h, w.Code, w.Body.String())
		}
	}
}

func TestAPersonWithNoRepositoryThroughTheAppIsRefused(t *testing.T) {
	t.Parallel()
	a, gh, _ := ownSignIn(t)
	gh.SignInAs(githubtest.User{ID: 2002, Login: "zed"})
	b := newBrowser(t, a)
	w := b.signIn("/")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "You have no access to a repository moor is installed on. Ask an organisation owner to add the moor app to one of yours.") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	if b.cookies["__Host-moor_session"] != nil || rows(t, a, "SELECT count(*) FROM people") != 0 {
		t.Error("a refused person got a session or a row")
	}
}

func TestAnExpiredAccessTokenIsRefreshedOnceUnderConcurrency(t *testing.T) {
	t.Parallel()
	a, gh, clk := ownSignIn(t)
	gh.SignInAs(mia)
	b := newBrowser(t, a)
	b.signIn("/")
	clk.add(8 * time.Hour)
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i], _ = b.me() })
	}
	wg.Wait()
	if codes[0] != http.StatusOK || codes[1] != http.StatusOK || gh.Refreshes() != 1 {
		t.Fatalf("answers %v after %d refreshes, want two 200 after one", codes, gh.Refreshes())
	}
}

func TestARefusedRefreshEndsThePersonsSessions(t *testing.T) {
	t.Parallel()
	a, gh, clk := ownSignIn(t)
	gh.SignInAs(mia)
	one, two := newBrowser(t, a), newBrowser(t, a)
	one.signIn("/")
	two.signIn("/")
	gh.Deauthorize("mia")
	clk.add(8 * time.Hour)
	if code, _ := one.me(); code != http.StatusUnauthorized {
		t.Fatalf("a refused refresh answered %d", code)
	}
	if n := rows(t, a, "SELECT count(*) FROM sign_in_sessions"); n != 0 {
		t.Errorf("%d sessions outlived the refused refresh", n)
	}
	if n := rows(t, a, "SELECT count(*) FROM people WHERE tokens IS NOT NULL"); n != 0 {
		t.Error("the refused pair is still kept")
	}
}

func TestSigningOutOfTheLastSessionRevokesThePair(t *testing.T) {
	t.Parallel()
	a, gh, _ := ownSignIn(t)
	gh.SignInAs(mia)
	one, two := newBrowser(t, a), newBrowser(t, a)
	one.signIn("/")
	two.signIn("/")
	if w := one.do(http.MethodPost, "/signout"); w.Code != http.StatusSeeOther {
		t.Fatalf("sign-out answered %d", w.Code)
	}
	if code, _ := one.me(); code != http.StatusUnauthorized || len(gh.Revoked()) != 0 {
		t.Fatalf("after one sign-out: %d, revoked %v", code, gh.Revoked())
	}
	if code, _ := two.me(); code != http.StatusOK {
		t.Fatalf("the other session ended: %d", code)
	}
	two.do(http.MethodPost, "/signout")
	if len(gh.Revoked()) != 1 || rows(t, a, "SELECT count(*) FROM people WHERE tokens IS NOT NULL") != 0 {
		t.Errorf("the last sign-out revoked %v and kept the pair", gh.Revoked())
	}
}

func TestASessionEndsAWeekIdleOrAMonthAfterSignIn(t *testing.T) {
	t.Parallel()
	a, gh, clk := ownSignIn(t)
	gh.SignInAs(mia)
	idle := newBrowser(t, a)
	idle.signIn("/")
	clk.add(7*24*time.Hour - time.Minute)
	if code, _ := idle.me(); code != http.StatusOK {
		t.Fatalf("a session used within the week answered %d", code)
	}
	clk.add(7 * 24 * time.Hour)
	if code, _ := idle.me(); code != http.StatusUnauthorized {
		t.Fatalf("a week idle answered %d", code)
	}
	busy := newBrowser(t, a)
	busy.signIn("/")
	for range 4 {
		clk.add(6 * 24 * time.Hour)
		if code, _ := busy.me(); code != http.StatusOK {
			t.Fatalf("a session in use answered %d", code)
		}
	}
	clk.add(6 * 24 * time.Hour)
	if code, _ := busy.me(); code != http.StatusUnauthorized {
		t.Fatalf("thirty days after sign-in answered %d", code)
	}
}

func TestOwnSignInNeedsTheAppsClientAndNoUserHeader(t *testing.T) {
	t.Parallel()
	env := map[string]string{"PORTAL_DATABASE_URL": "postgres://db.example.org/moor", "PORTAL_SECRET_KEY": testKeyB64, "PORTAL_SIGN_IN": "github"}
	getenv := func(k string) string { return env[k] }
	if _, err := parseConfig(nil, getenv); err == nil || !strings.Contains(err.Error(), "client id") {
		t.Fatalf("no client id: %v", err)
	}
	env["PORTAL_GITHUB_CLIENT_ID"], env["PORTAL_GITHUB_CLIENT_SECRET"] = githubtest.ClientID, githubtest.ClientSecret
	if c, err := parseConfig(nil, getenv); err != nil || !c.signIn.own() || c.signIn.identity == nil {
		t.Fatalf("own sign-in: %v", err)
	}
	env["PORTAL_SIGN_IN"] = "proxy"
	if _, err := parseConfig(nil, getenv); err == nil {
		t.Fatal("an unknown sign-in was taken")
	}
}

func TestSignInRefusesAReturnAddressOffThePortal(t *testing.T) {
	t.Parallel()
	a, _, _ := ownSignIn(t)
	b := newBrowser(t, a)
	for _, ret := range []string{"https://evil.example/x", "//evil.example/x", "/\\evil.example", "javascript:alert(1)"} {
		w := b.do(http.MethodGet, "/signin/start?"+url.Values{"return": {ret}}.Encode())
		if w.Code != http.StatusBadRequest || b.cookies["__Host-moor_signin"] != nil {
			t.Errorf("return %q answered %d %q", ret, w.Code, w.Header().Get("Location"))
		}
	}
}

// avatarOf is the avatar menu's markup in a page, which is what a person opens from the foot of the rail.
func avatarOf(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, "<div id=\"account-menu\"")
	if i < 0 {
		t.Fatalf("the rail has no avatar menu: %s", page)
	}
	j := strings.Index(page[i:], "</nav>")
	if j < 0 {
		t.Fatalf("the avatar menu does not end: %s", page[i:])
	}
	return page[i : i+j]
}

func TestTheAvatarMenuNamesThePersonLinksTheHomeAndSignsOut(t *testing.T) {
	t.Parallel()
	git := githometest.New(t, homePath, homeToken)
	a, gh, _ := ownSignIn(t, func(c *config) { c.home = homeConfig{repo: homeRepoName, every: time.Hour, gitBase: git.URL()} })
	gh.SignInAs(mia)
	b := newBrowser(t, a)
	b.signIn("/")
	menu := avatarOf(t, b.do(http.MethodGet, "/tasks").Body.String())
	for _, want := range []string{
		"<b>mia</b>",
		"@mia on GitHub",
		`role="menuitem" href="https://github.com/example-org/team-home"`,
		"Organisation home",
		"example-org/team-home",
		`<form method="post" action="/signout" hx-boost="false">`,
		"Sign out",
	} {
		if !strings.Contains(menu, want) {
			t.Errorf("the avatar menu lacks %q: %s", want, menu)
		}
	}
	if w := b.do(http.MethodPost, "/signout"); w.Code != http.StatusSeeOther {
		t.Fatalf("the menu's sign out answered %d", w.Code)
	}
	if code, _ := b.me(); code != http.StatusUnauthorized {
		t.Errorf("after the menu's sign out /api/me answered %d", code)
	}
}

func TestTheAvatarMenuHasNoHomeLinkWithoutAHomeRepositoryAndNamesALoginOnlyPerson(t *testing.T) {
	t.Parallel()
	a, gh, _ := ownSignIn(t)
	gh.SignInAs(githubtest.User{ID: 1002, Login: "noor", Repositories: []string{"example-org/shop-web"}})
	b := newBrowser(t, a)
	b.signIn("/")
	menu := avatarOf(t, b.do(http.MethodGet, "/tasks").Body.String())
	if !strings.Contains(menu, "<b>noor</b>") || !strings.Contains(menu, "@noor on GitHub") {
		t.Errorf("a person with no name is not shown by login: %s", menu)
	}
	if strings.Contains(menu, "Organisation home") {
		t.Errorf("a portal with no home repository links a home: %s", menu)
	}
}

func TestTheAvatarMenuOfAPortalBehindAHeaderHasNoSignOut(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	menu := avatarOf(t, a.do(get("Mia", "/tasks")).body)
	if !strings.Contains(menu, "<b>Mia</b>") || strings.Contains(menu, "signout") || strings.Contains(menu, " on GitHub") {
		t.Errorf("the header person's menu: %s", menu)
	}
}
