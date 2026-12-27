package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	publicAddress   = "https://moor.example.com"
	connectCallback = publicAddress + "/connect/github/callback"
)

// connectApp is a portal that can connect GitHub accounts through the fake GitHub, which lists the App's connect
// callback beside the one it signs people in on.
func connectApp(t *testing.T) (*app, *githubtest.Fake) {
	t.Helper()
	gh := githubtest.NewForTest(t)
	gh.AddCallback(connectCallback)
	a := newApp(t, func(c *config) {
		c.publicURL = publicAddress
		c.signIn.github.ClientID, c.signIn.github.ClientSecret = githubtest.ClientID, githubtest.ClientSecret
		c.signIn.github.WebURL, c.signIn.github.APIBase = gh.URL(), gh.URL()
	})
	return a, gh
}

// atGitHub is the browser sent to the authorize address to: where GitHub sends it back, which must be the connect
// callback, and what it says there.
func atGitHub(t *testing.T, to string) url.Values {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(to)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	back, err := resp.Location()
	if err != nil || resp.StatusCode != http.StatusFound || back.Scheme+"://"+back.Host+back.Path != connectCallback {
		t.Fatalf("authorize at GitHub answers %d, sending to %v (%v); want the connect callback", resp.StatusCode, back, err)
	}
	return back.Query()
}

// approve is the person at GitHub approving the authorize address to, signed in there as u. It gives the code GitHub sends
// back with the state.
func approve(t *testing.T, gh *githubtest.Fake, to string, u githubtest.User) string {
	t.Helper()
	gh.SignInAs(u)
	q := atGitHub(t, to)
	if q.Get("state") != stateOf(t, to) || q.Get("code") == "" {
		t.Fatalf("GitHub sent back %v, want the state it was given and a code", q)
	}
	return q.Get("code")
}

// deny is the person at GitHub pressing Cancel on the authorize address to. It gives what GitHub sends back.
func deny(t *testing.T, gh *githubtest.Fake, to string) url.Values {
	t.Helper()
	gh.DenyNext()
	return atGitHub(t, to)
}

// beginConnect is who opening Connect on Your keys: where it sends the browser, and the cookie it keeps.
func (a *app) beginConnect(who string) (to, cookie string) {
	a.t.Helper()
	r := a.do(get(who, "/connect/github?return=/settings/keys"))
	if r.code != http.StatusFound {
		a.t.Fatalf("connect answers %d %q", r.code, r.body)
	}
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == "__Host-moor_connect" && c.Value != "" {
			cookie = c.Name + "=" + c.Value
		}
	}
	if cookie == "" {
		a.t.Fatal("connect keeps no cookie")
	}
	return r.header.Get("Location"), cookie
}

func (a *app) finishConnect(who, cookie, state, code string) reply {
	a.t.Helper()
	return a.finishWith(who, cookie, url.Values{"code": {code}, "state": {state}})
}

// finishWith is the browser coming back from GitHub with q, and the account a forger would add.
func (a *app) finishWith(who, cookie string, q url.Values) reply {
	a.t.Helper()
	q.Set("id", "999")
	q.Set("login", "evil")
	r := get(who, "/connect/github/callback?"+q.Encode())
	r.headers = map[string]string{"Cookie": cookie}
	return a.do(r)
}

func stateOf(t *testing.T, to string) string {
	t.Helper()
	u, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}

var kaiAtGitHub = githubtest.User{ID: 1234, Login: "kai", Name: "Kai Example"}

func TestConnectingLinksTheAccountGitHubNamesAndYourKeysShowsIt(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	before := a.do(get("mia@example.com", "/settings/keys"))
	before.has(t, http.StatusOK, "Not connected", `href="/connect/github?return=%2Fsettings%2Fkeys"`)
	to, cookie := a.beginConnect("mia@example.com")
	code1 := approve(t, gh, to, kaiAtGitHub)
	done := a.finishConnect("mia@example.com", cookie, stateOf(t, to), code1)
	if done.code != http.StatusFound || done.header.Get("Location") != "/settings/keys" {
		t.Fatalf("callback answers %d to %q: %s", done.code, done.header.Get("Location"), done.body)
	}
	who, ok, err := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"})
	if err != nil || !ok || who != "mia@example.com" {
		t.Fatalf("GitHub 1234 is %q, %v, %v; want mia", who, ok, err)
	}
	if _, ok, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "999"}); ok {
		t.Error("the query's own account was linked")
	}
	after := a.do(get("mia@example.com", "/settings/keys"))
	after.has(t, http.StatusOK, "@kai", "Disconnect")
	after.lacks(t, "Not connected")
	// The fake takes a revoke only from the App's own client id and secret, so one revoked is one the App made.
	if got := gh.Revoked(); len(got) != 1 || !strings.HasPrefix(got[0], "ghu_") {
		t.Errorf("tokens revoked: %v; want the proof token once, as the App", got)
	}
}

func TestAnotherPersonCannotFinishAConnectThatWasNotTheirs(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	to, cookie := a.beginConnect("mia@example.com")
	code1 := approve(t, gh, to, kaiAtGitHub)
	a.finishConnect("lee@example.com", cookie, stateOf(t, to), code1).has(t, http.StatusBadRequest, "did not finish")
	if _, ok, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"}); ok {
		t.Error("an account was linked by the wrong person")
	}
}

func TestAConnectGitHubDeniedOrForgedLinksNothing(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	to, cookie := a.beginConnect("mia@example.com")
	state := stateOf(t, to)
	code1 := approve(t, gh, to, kaiAtGitHub)
	for name, r := range map[string]reply{
		"the person denied it": a.finishWith("mia@example.com", cookie, deny(t, gh, to)),
		"a forged state":       a.finishConnect("mia@example.com", cookie, state+"x", code1),
		"no cookie":            a.finishConnect("mia@example.com", "", state, code1),
		"a code not issued":    a.finishConnect("mia@example.com", cookie, state, "code-999"),
	} {
		if r.code != http.StatusBadRequest {
			t.Errorf("%s: %d %q, want 400", name, r.code, r.body)
		}
	}
	if _, ok, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"}); ok {
		t.Error("an account was linked")
	}
}

func TestDisconnectingDropsOnlyTheLinkOfThePersonWhoAsks(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	to, cookie := a.beginConnect("mia@example.com")
	code1 := approve(t, gh, to, kaiAtGitHub)
	a.finishConnect("mia@example.com", cookie, stateOf(t, to), code1).has(t, http.StatusFound)
	del := func(who string) reply {
		return a.do(req{method: http.MethodDelete, path: "/api/me/github/1234", person: who, headers: map[string]string{"HX-Request": "true"}})
	}
	del("lee@example.com").has(t, http.StatusUnprocessableEntity, "not connected to you")
	if _, ok, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"}); !ok {
		t.Fatal("another person dropped the link")
	}
	del("mia@example.com").has(t, http.StatusOK, "Not connected", "Disconnected")
	if _, ok, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"}); ok {
		t.Error("the link is still there")
	}
}

func TestWithoutTheAppsClientIDConnectingIsNotSetUpAndLinksNowhere(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	page := a.do(get("mia@example.com", "/settings/keys"))
	page.has(t, http.StatusOK, "Not set up on this portal")
	page.lacks(t, "/connect/github", "Not connected")
	a.do(get("mia@example.com", "/connect/github")).has(t, http.StatusNotFound)
	a.do(get("mia@example.com", "/connect/github/callback")).has(t, http.StatusNotFound)
}

func TestAnAppWithOnlyHalfItsSettingsConnectsNothing(t *testing.T) {
	t.Parallel()
	for name, tune := range map[string]func(*config){
		"no secret":     func(c *config) { c.signIn.github.ClientSecret = "" },
		"no id":         func(c *config) { c.signIn.github.ClientID = "" },
		"no public url": func(c *config) { c.publicURL = "" },
	} {
		gh := githubtest.NewForTest(t)
		a := newApp(t, func(c *config) {
			c.publicURL = publicAddress
			c.signIn.github.ClientID, c.signIn.github.ClientSecret = githubtest.ClientID, githubtest.ClientSecret
			c.signIn.github.WebURL, c.signIn.github.APIBase = gh.URL(), gh.URL()
			tune(c)
		})
		a.do(get("mia@example.com", "/connect/github")).has(t, http.StatusNotFound)
		page := a.do(get("mia@example.com", "/settings/keys"))
		page.has(t, http.StatusOK, "Not set up on this portal")
		page.lacks(t, "/connect/github")
		if t.Failed() {
			t.Fatalf("with %s", name)
		}
	}
}

// GitHub refuses a code exchanged with a client secret that is not the App's, so a portal set up with a wrong one connects
// nobody and says so.
func TestAPortalWithAWrongClientSecretConnectsNobody(t *testing.T) {
	t.Parallel()
	gh := githubtest.NewForTest(t)
	gh.AddCallback(connectCallback)
	a := newApp(t, func(c *config) {
		c.publicURL = publicAddress
		c.signIn.github.ClientID, c.signIn.github.ClientSecret = githubtest.ClientID, "not-the-apps-secret"
		c.signIn.github.WebURL, c.signIn.github.APIBase = gh.URL(), gh.URL()
	})
	to, cookie := a.beginConnect("mia@example.com")
	code := approve(t, gh, to, kaiAtGitHub)
	a.finishConnect("mia@example.com", cookie, stateOf(t, to), code).has(t, http.StatusBadRequest)
	if _, ok, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"}); ok {
		t.Error("an account was linked with a wrong client secret")
	}
}

func TestAConnectComesBackOnlyToAPathOnThePortal(t *testing.T) {
	t.Parallel()
	a, _ := connectApp(t)
	for _, ret := range []string{"https://evil.example/", "//evil.example", "/\\evil.example"} {
		a.do(get("mia@example.com", "/connect/github?return="+url.QueryEscape(ret))).has(t, http.StatusBadRequest, "path on this portal")
	}
}

func TestAServiceTokenCannotConnectAnAccount(t *testing.T) {
	t.Parallel()
	r := reachAppWith(t, func(c *config) { c.publicURL = publicAddress })
	tok := r.as(ana).mint("nightly")
	for _, q := range []req{
		asService(http.MethodGet, "/connect/github", tok, ""),
		asService(http.MethodGet, "/connect/github/callback", tok, ""),
		asService(http.MethodDelete, "/api/me/github/3001", tok, ""),
	} {
		r.do(q).has(t, http.StatusForbidden, "A service token cannot store keys. Sign in as yourself.")
	}
}

func TestSigningInWithGitHubLinksTheAccountAndYourKeysNamesItWithNothingToChange(t *testing.T) {
	t.Parallel()
	r := reachAppWith(t, func(c *config) { c.publicURL = publicAddress })
	b := r.as(ana)
	who, ok, err := r.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "3001"})
	if err != nil || !ok || who.Kind() != domain.PersonForge || !strings.HasSuffix(string(who), "/3001") {
		t.Fatalf("GitHub 3001 is %q, %v, %v; want the forge person they signed in as", who, ok, err)
	}
	page := b.call(get("", "/settings/keys"))
	page.has(t, http.StatusOK, "@ana", "Connected through sign-in")
	page.lacks(t, "Disconnect", "/connect/github", "Not connected")
	b.call(req{method: http.MethodDelete, path: "/api/me/github/3001"}).has(t, http.StatusBadRequest, "signed in")
}

func TestAPersonSignedInWithGitHubCannotBeginOrFinishAConnect(t *testing.T) {
	t.Parallel()
	r := reachAppWith(t, func(c *config) { c.publicURL = publicAddress })
	b := r.as(ana)
	b.call(get("", "/connect/github?return=/settings/keys")).has(t, http.StatusBadRequest, msgSignedInWithGitHub)
	b.call(get("", "/connect/github/callback?code=c&state=s")).has(t, http.StatusBadRequest, msgSignedInWithGitHub)
}

// A session older than the accounts table has no link row until the person signs in again. Your keys names the
// account they signed in with all the same, and says nothing is taken.
func TestASessionFromBeforeTheAccountsTableShowsTheAccountConnectedThroughSignIn(t *testing.T) {
	t.Parallel()
	r := reachAppWith(t, func(c *config) { c.publicURL = publicAddress })
	b := r.as(ana)
	r.exec("DELETE FROM person_accounts")
	page := b.call(get("", "/settings/keys"))
	page.has(t, http.StatusOK, `data-account="3001"`, "@ana", "Connected through sign-in")
	page.lacks(t, msgTakenAccount, "Not connected", "/connect/github")
}

func TestAPersonSignedInWithGitHubIsToldTheirAccountIsTakenOnlyWhenAnotherPersonHoldsIt(t *testing.T) {
	t.Parallel()
	r := reachAppWith(t, func(c *config) { c.publicURL = publicAddress })
	b := r.as(ana)
	r.exec("UPDATE person_accounts SET person = 'mia@example.com' WHERE account_id = '3001'")
	page := b.call(get("", "/settings/keys"))
	page.has(t, http.StatusOK, msgTakenAccount, "Not connected")
	page.lacks(t, `data-account="3001"`, "Connected through sign-in")
}

// exec runs statements on the portal's database.
func (a *app) exec(statements string) {
	a.t.Helper()
	conn, err := pgx.Connect(context.Background(), a.dsn)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(), statements); err != nil {
		a.t.Fatal(err)
	}
}

const (
	msgSignedInWithGitHub = "You signed in with GitHub, so that account is already connected."
	msgTakenAccount       = "That GitHub account is connected to another person here. They can disconnect it under Your keys."
)

func TestConnectingAnAccountAnotherPersonHoldsIsRefusedAndNamesNobody(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	to, cookie := a.beginConnect("mia@example.com")
	code1 := approve(t, gh, to, kaiAtGitHub)
	a.finishConnect("mia@example.com", cookie, stateOf(t, to), code1).has(t, http.StatusFound)
	to, cookie = a.beginConnect("lee@example.com")
	code2 := approve(t, gh, to, kaiAtGitHub)
	done := a.finishConnect("lee@example.com", cookie, stateOf(t, to), code2)
	back := done.header.Get("Location")
	if done.code != http.StatusFound || !strings.HasPrefix(back, "/settings/keys?") {
		t.Fatalf("callback answers %d to %q: %s", done.code, back, done.body)
	}
	page := a.do(get("lee@example.com", back))
	page.has(t, http.StatusOK, msgTakenAccount, "Not connected")
	page.lacks(t, "mia", "@kai")
	if who, _, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"}); who != "mia@example.com" {
		t.Fatalf("GitHub 1234 is %q, want it left with mia", who)
	}
	if got := gh.Revoked(); len(got) != 2 {
		t.Errorf("%d tokens revoked, want both proofs", len(got))
	}
}

func TestConnectingTheAccountOneHoldsAgainKeepsIt(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	for range 2 {
		to, cookie := a.beginConnect("mia@example.com")
		code := approve(t, gh, to, kaiAtGitHub)
		done := a.finishConnect("mia@example.com", cookie, stateOf(t, to), code)
		if done.code != http.StatusFound || done.header.Get("Location") != "/settings/keys" {
			t.Fatalf("callback answers %d to %q: %s", done.code, done.header.Get("Location"), done.body)
		}
	}
	a.do(get("mia@example.com", "/settings/keys")).has(t, http.StatusOK, "@kai", "Disconnect")
}
