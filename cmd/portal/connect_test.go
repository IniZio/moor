package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const (
	appClientID     = "Iv1.testapp"
	appClientSecret = "test-app-secret"
	publicAddress   = "https://moor.example.com"
	connectCallback = publicAddress + "/connect/github/callback"
)

// userAuth is GitHub's user authorization as its reference for a GitHub App's web application flow gives it: an
// approved authorize holds a code for a GitHub user and the PKCE challenge it came with, the token endpoint answers the
// code once with a token, and GET /user names the user a token belongs to.
type userAuth struct {
	mu      sync.Mutex
	codes   map[string]approved
	tokens  map[string]ghUser
	revoked []string
	badAuth []string
}

type approved struct {
	user      ghUser
	challenge string
}

type ghUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

func newUserAuth(t *testing.T) (*userAuth, *httptest.Server) {
	t.Helper()
	g := &userAuth{codes: map[string]approved{}, tokens: map[string]ghUser{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", g.token)
	mux.HandleFunc("GET /user", g.user)
	mux.HandleFunc("DELETE /applications/{client}/token", g.revoke)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return g, srv
}

// approve is the person at GitHub approving the authorize address to, signed in there as u.
func (g *userAuth) approve(t *testing.T, to string, u ghUser, code string) {
	t.Helper()
	au, err := url.Parse(to)
	if err != nil || au.Path != "/login/oauth/authorize" {
		t.Fatalf("not the authorize address: %q", to)
	}
	q := au.Query()
	if q.Get("client_id") != appClientID || q.Get("redirect_uri") != connectCallback || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("authorize sent %v", q)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.codes[code] = approved{user: u, challenge: q.Get("code_challenge")}
}

func (g *userAuth) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f := r.PostForm
	g.mu.Lock()
	defer g.mu.Unlock()
	ap, ok := g.codes[f.Get("code")]
	delete(g.codes, f.Get("code"))
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	w.Header().Set("Content-Type", "application/json")
	if !ok || f.Get("client_id") != appClientID || f.Get("client_secret") != appClientSecret || f.Get("redirect_uri") != connectCallback ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != ap.challenge {
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
		return
	}
	tok := "ghu_" + ap.user.Login
	g.tokens[tok] = ap.user
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": tok, "token_type": "bearer", "scope": ""})
}

func (g *userAuth) user(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	u, ok := g.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(u)
}

func (g *userAuth) revoke(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"access_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	g.mu.Lock()
	defer g.mu.Unlock()
	if user, pass, ok := r.BasicAuth(); !ok || user != appClientID || pass != appClientSecret {
		g.badAuth = append(g.badAuth, in.Token)
	}
	g.revoked = append(g.revoked, in.Token)
	delete(g.tokens, in.Token)
	w.WriteHeader(http.StatusNoContent)
}

func (g *userAuth) revokedTokens() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.revoked...)
}

// connectApp is a portal that can connect GitHub accounts through g.
func connectApp(t *testing.T) (*app, *userAuth) {
	t.Helper()
	g, srv := newUserAuth(t)
	a := newApp(t, func(c *config) {
		c.publicURL = publicAddress
		c.signIn.github.ClientID, c.signIn.github.ClientSecret = appClientID, appClientSecret
		c.signIn.github.WebURL, c.signIn.github.APIBase = srv.URL, srv.URL
	})
	return a, g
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
	r := get(who, "/connect/github/callback?"+url.Values{"code": {code}, "state": {state}, "id": {"999"}, "login": {"evil"}}.Encode())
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

var kaiAtGitHub = ghUser{ID: 1234, Login: "kai"}

func TestConnectingLinksTheAccountGitHubNamesAndYourKeysShowsIt(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	before := a.do(get("mia@example.com", "/settings/keys"))
	before.has(t, http.StatusOK, "Not connected", `href="/connect/github?return=%2Fsettings%2Fkeys"`)
	to, cookie := a.beginConnect("mia@example.com")
	gh.approve(t, to, kaiAtGitHub, "code-1")
	done := a.finishConnect("mia@example.com", cookie, stateOf(t, to), "code-1")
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
	if got := gh.revokedTokens(); len(got) != 1 || got[0] != "ghu_kai" || len(gh.badAuth) != 0 {
		t.Errorf("%d tokens revoked, %d with a wrong login; want the proof token once, as the App", len(got), len(gh.badAuth))
	}
}

func TestAnotherPersonCannotFinishAConnectThatWasNotTheirs(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	to, cookie := a.beginConnect("mia@example.com")
	gh.approve(t, to, kaiAtGitHub, "code-1")
	a.finishConnect("lee@example.com", cookie, stateOf(t, to), "code-1").has(t, http.StatusBadRequest, "did not finish")
	if _, ok, _ := a.store().PersonOf(context.Background(), domain.Account{Surface: domain.SurfaceGitHub, ID: "1234"}); ok {
		t.Error("an account was linked by the wrong person")
	}
}

func TestAConnectGitHubDeniedOrForgedLinksNothing(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	to, cookie := a.beginConnect("mia@example.com")
	state := stateOf(t, to)
	gh.approve(t, to, kaiAtGitHub, "code-1")
	for name, r := range map[string]reply{
		"the person denied it": a.finishConnect("mia@example.com", cookie, state, ""),
		"a forged state":       a.finishConnect("mia@example.com", cookie, state+"x", "code-1"),
		"no cookie":            a.finishConnect("mia@example.com", "", state, "code-1"),
		"a code not issued":    a.finishConnect("mia@example.com", cookie, state, "code-2"),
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
	gh.approve(t, to, kaiAtGitHub, "code-1")
	a.finishConnect("mia@example.com", cookie, stateOf(t, to), "code-1").has(t, http.StatusFound)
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
		_, srv := newUserAuth(t)
		a := newApp(t, func(c *config) {
			c.publicURL = publicAddress
			c.signIn.github.ClientID, c.signIn.github.ClientSecret = appClientID, appClientSecret
			c.signIn.github.WebURL, c.signIn.github.APIBase = srv.URL, srv.URL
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
	gh.approve(t, to, kaiAtGitHub, "code-1")
	a.finishConnect("mia@example.com", cookie, stateOf(t, to), "code-1").has(t, http.StatusFound)
	to, cookie = a.beginConnect("lee@example.com")
	gh.approve(t, to, kaiAtGitHub, "code-2")
	done := a.finishConnect("lee@example.com", cookie, stateOf(t, to), "code-2")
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
	if got := gh.revokedTokens(); len(got) != 2 {
		t.Errorf("%d tokens revoked, want both proofs", len(got))
	}
}

func TestConnectingTheAccountOneHoldsAgainKeepsIt(t *testing.T) {
	t.Parallel()
	a, gh := connectApp(t)
	for _, code := range []string{"code-1", "code-2"} {
		to, cookie := a.beginConnect("mia@example.com")
		gh.approve(t, to, kaiAtGitHub, code)
		done := a.finishConnect("mia@example.com", cookie, stateOf(t, to), code)
		if done.code != http.StatusFound || done.header.Get("Location") != "/settings/keys" {
			t.Fatalf("%s: callback answers %d to %q: %s", code, done.code, done.header.Get("Location"), done.body)
		}
	}
	a.do(get("mia@example.com", "/settings/keys")).has(t, http.StatusOK, "@kai", "Disconnect")
}
