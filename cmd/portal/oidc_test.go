package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/oauth2-proxy/mockoidc"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/signin"
)

// oidcPortal is a portal whose people sign in through a mock OpenID provider, on a clock the test moves.
func oidcPortal(t *testing.T) (*app, *mockoidc.MockOIDC, *testClock) {
	t.Helper()
	return oidcPortalOn(t, pgtest.DSN(t))
}

// oidcPortalOn is oidcPortal on the database dsn names, which other portals may share.
func oidcPortalOn(t *testing.T, dsn string) (*app, *mockoidc.MockOIDC, *testClock) {
	t.Helper()
	m, err := mockoidc.Run()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Shutdown() })
	clk := &testClock{t: time.Now().UTC()}
	a := newAppOn(t, dsn, func(c *config) {
		c.publicURL = "https://portal.example.test"
		c.signIn = signInConfig{mode: signInOIDC, clock: clk.Now, oidc: oidcConfigOf(m)}
		if err := c.signIn.check(); err != nil {
			t.Fatal(err)
		}
	})
	return a, m, clk
}

func oidcConfigOf(m *mockoidc.MockOIDC) signin.OIDCConfig {
	cfg := m.Config()
	return signin.OIDCConfig{Issuer: cfg.Issuer, ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret}
}

// toProvider asks the portal for path as a signed-out browser and gives the provider's address it is sent to.
func (b *browser) toProvider(path string) *url.URL {
	b.t.Helper()
	w := b.do(http.MethodGet, path)
	if w.Code != http.StatusFound {
		b.t.Fatalf("a signed-out %s answered %d %s", path, w.Code, w.Body.String())
	}
	to, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		b.t.Fatal(err)
	}
	return to
}

func TestOIDCSendsASignedOutBrowserStraightToTheProviderWithPKCE(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	b := newBrowser(t, a)
	to := b.toProvider("/tasks?state=failed")
	q := to.Query()
	if !strings.HasPrefix(to.String(), m.AuthorizationEndpoint()+"?") || q.Get("response_type") != "code" ||
		q.Get("client_id") != m.Config().ClientID || q.Get("redirect_uri") != "https://portal.example.test/oauth2/callback" ||
		q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || q.Get("state") == "" ||
		!strings.Contains(" "+q.Get("scope")+" ", " openid ") || !strings.Contains(" "+q.Get("scope")+" ", " email ") ||
		!strings.Contains(" "+q.Get("scope")+" ", " profile ") {
		t.Fatalf("sent to %s", to)
	}
	c := b.cookies["__Host-moor_signin"]
	if c == nil || !c.HttpOnly || !c.Secure || strings.Contains(c.Value, q.Get("state")) {
		t.Fatalf("state cookie %+v: it must be sealed and keep the state hidden", c)
	}
}

func TestOIDCRefusesACallbackWhoseStateDoesNotMatch(t *testing.T) {
	t.Parallel()
	a, _, _ := oidcPortal(t)
	b := newBrowser(t, a)
	back := b.approve(b.toProvider("/").String())
	wrong := strings.Replace(back, "state=", "state=x", 1)
	if w := b.do(http.MethodGet, wrong); w.Code != http.StatusBadRequest || b.cookies["__Host-moor_session"] != nil {
		t.Fatalf("a wrong state answered %d %s", w.Code, w.Body.String())
	}
	stranger := newBrowser(t, a)
	if w := stranger.do(http.MethodGet, b.approve(b.toProvider("/").String())); w.Code != http.StatusBadRequest || stranger.cookies["__Host-moor_session"] != nil {
		t.Fatalf("a callback without the state cookie answered %d", w.Code)
	}
}

func TestOIDCSignsInAsTheEmailAndReturnsToThePathItBeganFor(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	m.QueueUser(&mockoidc.MockUser{Subject: "u1", Email: "ana@example.com", EmailVerified: true})
	b := newBrowser(t, a)
	done := b.do(http.MethodGet, b.approve(b.toProvider("/tasks?state=failed").String()))
	if done.Code != http.StatusFound || done.Header().Get("Location") != "/tasks?state=failed" {
		t.Fatalf("callback answered %d to %q", done.Code, done.Header().Get("Location"))
	}
	c := b.cookies["__Host-moor_session"]
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || strings.Contains(c.Value, "ana@") {
		t.Fatalf("session cookie %+v", c)
	}
	if code, me := b.me(); code != http.StatusOK || me["name"] != "ana@example.com" {
		t.Fatalf("/api/me: %d %v", code, me)
	}
	if w := b.do(http.MethodGet, "/tasks?state=failed"); w.Code != http.StatusOK {
		t.Fatalf("the page after sign-in answered %d", w.Code)
	}
}

// unverified is a user whose ID token says outright that their email is not verified.
type unverified struct{ *mockoidc.MockUser }

func (u unverified) Claims(_ []string, c *mockoidc.IDTokenClaims) (jwt.Claims, error) {
	return &struct {
		*mockoidc.IDTokenClaims
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}{c, u.Email, false}, nil
}

func TestOIDCRefusesAnUnverifiedEmail(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	m.QueueUser(unverified{&mockoidc.MockUser{Subject: "u2", Email: "eve@example.com"}})
	b := newBrowser(t, a)
	if w := b.do(http.MethodGet, b.approve(b.toProvider("/").String())); w.Code != http.StatusBadRequest || b.cookies["__Host-moor_session"] != nil {
		t.Fatalf("an unverified email answered %d", w.Code)
	}
}

// emailOnlyInUserinfo is a user whose ID token carries no email, as a public client's ID token at Authgear, so the email
// is only at the userinfo endpoint. verified, when set, is the email_verified the endpoint gives.
type emailOnlyInUserinfo struct {
	*mockoidc.MockUser
	verified *bool
}

func (u emailOnlyInUserinfo) Claims(_ []string, c *mockoidc.IDTokenClaims) (jwt.Claims, error) {
	return c, nil
}

func (u emailOnlyInUserinfo) Userinfo([]string) ([]byte, error) {
	return json.Marshal(struct { //nolint:wrapcheck // the mock provider answers 500 with it
		Subject  string `json:"sub"`
		Email    string `json:"email"`
		Verified *bool  `json:"email_verified,omitempty"`
	}{u.Subject, u.Email, u.verified})
}

func TestOIDCReadsTheEmailFromUserinfoWhenTheIDTokenHasNone(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	yes := true
	m.QueueUser(emailOnlyInUserinfo{&mockoidc.MockUser{Subject: "u3", Email: "bo@example.com"}, &yes})
	b := newBrowser(t, a)
	b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
	if code, me := b.me(); code != http.StatusOK || me["name"] != "bo@example.com" {
		t.Fatalf("/api/me: %d %v", code, me)
	}
}

func TestOIDCRefusesAnUnverifiedEmailFromUserinfo(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	no := false
	m.QueueUser(emailOnlyInUserinfo{&mockoidc.MockUser{Subject: "u4", Email: "eve@example.com"}, &no})
	b := newBrowser(t, a)
	if w := b.do(http.MethodGet, b.approve(b.toProvider("/").String())); w.Code != http.StatusBadRequest || b.cookies["__Host-moor_session"] != nil {
		t.Fatalf("an unverified userinfo email answered %d", w.Code)
	}
}

func TestOIDCAnswersASignedOutJSONRequestWith401(t *testing.T) {
	t.Parallel()
	a, _, _ := oidcPortal(t)
	b := newBrowser(t, a)
	for _, path := range []string{"/api/me", "/api/tasks"} {
		if w := b.do(http.MethodGet, path, "Accept", "application/json"); w.Code != http.StatusUnauthorized || w.Header().Get("Location") != "" {
			t.Errorf("%s answered %d to %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if w := b.do(http.MethodGet, "/tasks", "Accept", "application/json"); w.Code != http.StatusUnauthorized {
		t.Errorf("a page asked for as JSON answered %d", w.Code)
	}
	if w := b.do(http.MethodGet, "/api/me", "X-Forwarded-Email", "ana@example.com"); w.Code != http.StatusUnauthorized {
		t.Errorf("the proxy's header signed someone in: %d", w.Code)
	}
}

func TestOIDCKeepsServiceTokensWorkingAsBearer(t *testing.T) {
	t.Parallel()
	a, _, _ := oidcPortal(t)
	b := newBrowser(t, a)
	b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
	tok := b.mint("agent")
	a.do(asService(http.MethodGet, "/api/me", tok, "")).has(t, http.StatusOK, `"name":"agent"`)
	a.do(asService(http.MethodGet, "/tasks", tok, "")).has(t, http.StatusOK)
}

func TestOIDCSendsAnEndedSessionBackToTheProvider(t *testing.T) {
	t.Parallel()
	a, m, clk := oidcPortal(t)
	b := newBrowser(t, a)
	b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
	if code, _ := b.me(); code != http.StatusOK {
		t.Fatalf("signed in, /api/me answered %d", code)
	}
	clk.add(7*24*time.Hour - time.Minute)
	if code, _ := b.me(); code != http.StatusOK {
		t.Fatalf("a session in its last minute answered %d", code)
	}
	clk.add(time.Minute)
	if code, _ := b.me(); code != http.StatusUnauthorized {
		t.Fatalf("an ended session answered %d", code)
	}
	if to := b.toProvider("/settings"); !strings.HasPrefix(to.String(), m.AuthorizationEndpoint()+"?") {
		t.Fatalf("an ended session went to %s", to)
	}
}

func TestOIDCSignOutDropsTheSession(t *testing.T) {
	t.Parallel()
	a, _, _ := oidcPortal(t)
	b := newBrowser(t, a)
	b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
	w := b.do(http.MethodPost, "/signout")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/signed-out" || b.cookies["__Host-moor_session"] != nil {
		t.Fatalf("sign-out answered %d to %q", w.Code, w.Header().Get("Location"))
	}
	if code, _ := b.me(); code != http.StatusUnauthorized {
		t.Fatalf("after sign-out /api/me answered %d", code)
	}
}

func TestOIDCSignedOutPageNeedsNoSessionAndOffersSignIn(t *testing.T) {
	t.Parallel()
	a, _, _ := oidcPortal(t)
	b := newBrowser(t, a)
	w := b.do(http.MethodGet, "/signed-out")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/signin/start?return=/"`) ||
		!strings.Contains(w.Body.String(), "signed out") {
		t.Fatalf("the signed-out page answered %d %s", w.Code, w.Body.String())
	}
}

func TestOIDCSignInNeedsTheIssuerClientAndPublicURLAndNoUserHeader(t *testing.T) {
	t.Parallel()
	env := map[string]string{"PORTAL_DATABASE_URL": "postgres://db.example.org/moor", "PORTAL_SECRET_KEY": testKeyB64, "PORTAL_SIGN_IN": "oidc"}
	getenv := func(k string) string { return env[k] }
	if _, err := parseConfig(nil, getenv); err == nil || !strings.Contains(err.Error(), "oidc-issuer") {
		t.Fatalf("no issuer: %v", err)
	}
	env["PORTAL_OIDC_ISSUER"], env["PORTAL_OIDC_CLIENT_ID"] = "https://id.example.org", "portal"
	if _, err := parseConfig(nil, getenv); err == nil || !strings.Contains(err.Error(), "public-url") {
		t.Fatalf("no public URL: %v", err)
	}
	env["PORTAL_PUBLIC_URL"] = "https://portal.example.org"
	c, err := parseConfig(nil, getenv)
	if err != nil || !c.signIn.own() || c.signIn.oidc.ClientSecret != "" {
		t.Fatalf("oidc sign-in without a secret: %+v, %v", c.signIn, err)
	}
	env["PORTAL_OIDC_CLIENT_SECRET"] = "s3cret"
	if c, err := parseConfig(nil, getenv); err != nil || c.signIn.oidc.ClientSecret != "s3cret" {
		t.Fatalf("oidc sign-in with a secret: %v", err)
	}
}

func TestOIDCPortalStartsWhileTheProviderIsAway(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(c *config) {
		c.publicURL = "https://portal.example.test"
		c.signIn = signInConfig{mode: signInOIDC, oidc: signin.OIDCConfig{Issuer: "http://127.0.0.1:1/away", ClientID: "portal"}}
	})
	b := newBrowser(t, a)
	if code, _ := b.me(); code != http.StatusUnauthorized {
		t.Fatalf("/api/me answered %d", code)
	}
	if w := b.do(http.MethodGet, "/"); w.Code != http.StatusInternalServerError {
		t.Fatalf("a page with the provider away answered %d", w.Code)
	}
}

// profiled is a user whose ID token carries token beside a verified email, and whose userinfo answer carries info.
type profiled struct {
	*mockoidc.MockUser
	token, info map[string]any
}

func (u profiled) Claims(_ []string, c *mockoidc.IDTokenClaims) (jwt.Claims, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err //nolint:wrapcheck // the mock provider answers 500 with it
	}
	out := jwt.MapClaims{"email": u.Email, "email_verified": true}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err //nolint:wrapcheck // the mock provider answers 500 with it
	}
	maps.Copy(out, u.token)
	return out, nil
}

func (u profiled) Userinfo([]string) ([]byte, error) {
	out := map[string]any{"sub": u.Subject}
	maps.Copy(out, u.info)
	return json.Marshal(out) //nolint:wrapcheck // the mock provider answers 500 with it
}

func TestOIDCKeepsTheNameTheProviderGivesAtEachSignIn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		token, info map[string]any
		want        string
	}{
		{"in the ID token", map[string]any{"name": "Ana Lima"}, map[string]any{"name": "Not Read"}, "Ana Lima"},
		{"only at userinfo", nil, map[string]any{"name": "Ana Lima"}, "Ana Lima"},
		{"as given and family names", nil, map[string]any{"given_name": "Ana", "family_name": "Lima"}, "Ana Lima"},
		{"nowhere", nil, nil, ""},
	} {
		a, m, _ := oidcPortal(t)
		a.exec("INSERT INTO person_names (person, name) VALUES ('ana@example.com', 'Old Name')")
		m.QueueUser(profiled{&mockoidc.MockUser{Subject: "u9", Email: "ana@example.com"}, c.token, c.info})
		b := newBrowser(t, a)
		b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
		if code, me := b.me(); code != http.StatusOK || me["name"] != "ana@example.com" {
			t.Fatalf("%s: /api/me: %d %v", c.name, code, me)
		}
		names, err := a.store().Names(context.Background(), []domain.Person{"ana@example.com"})
		if err != nil || names["ana@example.com"] != c.want {
			t.Errorf("%s: the kept name is %q (%v), want %q", c.name, names["ana@example.com"], err, c.want)
		}
	}
}

// unreachableInfo is a profiled user whose userinfo endpoint answers 500.
type unreachableInfo struct{ profiled }

func (unreachableInfo) Userinfo([]string) ([]byte, error) { return nil, errors.New("userinfo is down") }

func TestOIDCSignsAPersonInWithoutANameWhenUserinfoFails(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	a.exec("INSERT INTO person_names (person, name) VALUES ('ana@example.com', 'Old Name')")
	m.QueueUser(unreachableInfo{profiled{&mockoidc.MockUser{Subject: "u9", Email: "ana@example.com"}, nil, nil}})
	b := newBrowser(t, a)
	b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
	if code, me := b.me(); code != http.StatusOK || me["name"] != "ana@example.com" {
		t.Fatalf("/api/me: %d %v", code, me)
	}
	names, err := a.store().Names(context.Background(), []domain.Person{"ana@example.com"})
	if err != nil || names["ana@example.com"] != "" {
		t.Errorf("the kept name is %q (%v), want none", names["ana@example.com"], err)
	}
}
