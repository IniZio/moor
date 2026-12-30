package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/oauth2-proxy/mockoidc"
)

// started is the portal's answer to a command that starts a sign-in.
type started struct {
	DeviceCode string `json:"device_code"`
	UserCode   string `json:"user_code"`
	VerifyURI  string `json:"verification_uri"`
	Complete   string `json:"verification_uri_complete"`
	Interval   int    `json:"interval"`
	ExpiresIn  int    `json:"expires_in"`
}

func startDevice(t *testing.T, a *app, name string) started {
	t.Helper()
	w := a.do(req{method: http.MethodPost, path: "/signin/device", json: true, body: `{"name":"` + name + `"}`})
	var s started
	if w.code != http.StatusOK || json.Unmarshal([]byte(w.body), &s) != nil {
		t.Fatalf("start answered %d %s", w.code, w.body)
	}
	return s
}

func pollDevice(a *app, deviceCode string) reply {
	return a.do(req{method: http.MethodPost, path: "/signin/device/token", json: true, body: `{"device_code":"` + deviceCode + `"}`})
}

// oidcSignedIn is a browser signed in to the OIDC portal as email.
func oidcSignedIn(t *testing.T, a *app, m *mockoidc.MockOIDC, email string) *browser {
	t.Helper()
	m.QueueUser(&mockoidc.MockUser{Subject: email, Email: email, EmailVerified: true})
	b := newBrowser(t, a)
	b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
	if code, me := b.me(); code != http.StatusOK || me["name"] != email {
		t.Fatalf("%s did not sign in: %d %v", email, code, me)
	}
	return b
}

func (b *browser) decide(action, userCode string, headers ...string) reply {
	b.t.Helper()
	r := req{method: http.MethodPost, path: "/signin/device/" + action, form: url.Values{"code": {userCode}}, headers: map[string]string{}}
	for i := 0; i+1 < len(headers); i += 2 {
		r.headers[headers[i]] = headers[i+1]
	}
	return b.call(r)
}

func TestDeviceSignInApprovedInTheBrowserGivesTheCommandThePersonsSession(t *testing.T) {
	t.Parallel()
	a, m, clk := oidcPortal(t)
	s := startDevice(t, a, "moor on laptop")
	if !regexp.MustCompile(`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`).MatchString(s.UserCode) || len(s.DeviceCode) < 43 ||
		s.VerifyURI != "https://portal.example.test/signin/device" || s.Complete != s.VerifyURI+"?code="+s.UserCode ||
		s.Interval != 2 || s.ExpiresIn != 600 {
		t.Fatalf("started %+v", s)
	}
	pollDevice(a, s.DeviceCode).has(t, http.StatusAccepted, "authorization_pending")
	b := oidcSignedIn(t, a, m, "ana@example.com")
	page := b.call(req{method: http.MethodGet, path: strings.TrimPrefix(s.Complete, "https://portal.example.test")})
	page.has(t, http.StatusOK, "You are signed in as ana@example.com.", "It says it is: moor on laptop", "own words",
		"It started at "+clk.Now().Format("15:04")+" UTC", s.UserCode, "Approve only if you started this yourself just now.",
		`action="/signin/device/approve"`, `action="/signin/device/refuse"`)
	b.decide("approve", s.UserCode).has(t, http.StatusOK, "Go back to your terminal.")
	got := pollDevice(a, s.DeviceCode)
	got.has(t, http.StatusOK, `"login":"ana@example.com"`)
	var tok struct{ Token string }
	_ = json.Unmarshal([]byte(got.body), &tok)
	a.do(asService(http.MethodGet, "/api/me", tok.Token, "")).has(t, http.StatusOK, `"name":"ana@example.com"`)
	pollDevice(a, s.DeviceCode).has(t, http.StatusBadRequest, "Sign-in did not finish. Start it again.")
	b.decide("approve", s.UserCode).has(t, http.StatusNotFound, `name="code"`)
	clk.add(7 * 24 * time.Hour)
	if w := a.do(asService(http.MethodGet, "/api/me", tok.Token, "")); w.code != http.StatusUnauthorized {
		t.Fatalf("the command's session outlived a browser's: %d", w.code)
	}
}

func TestDeviceSignInGivesTheTokenOnlyForTheDeviceCode(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	s := startDevice(t, a, "moor on laptop")
	oidcSignedIn(t, a, m, "ana@example.com").decide("approve", s.UserCode).has(t, http.StatusOK)
	for _, code := range []string{s.UserCode, strings.ReplaceAll(s.UserCode, "-", ""), s.DeviceCode + "x"} {
		pollDevice(a, code).has(t, http.StatusBadRequest, "Sign-in did not finish. Start it again.")
	}
	pollDevice(a, s.DeviceCode).has(t, http.StatusOK, `"login":"ana@example.com"`)
}

func TestDeviceSignInRefusedTellsTheCommand(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	s := startDevice(t, a, "moor on laptop")
	b := oidcSignedIn(t, a, m, "ana@example.com")
	b.decide("refuse", s.UserCode).has(t, http.StatusOK, "Go back to your terminal.")
	b.decide("approve", s.UserCode).has(t, http.StatusNotFound)
	pollDevice(a, s.DeviceCode).has(t, http.StatusForbidden, "refused")
}

func TestDeviceSignInPastItsTimeCannotBeApprovedOrRedeemed(t *testing.T) {
	t.Parallel()
	a, m, clk := oidcPortal(t)
	s := startDevice(t, a, "moor on laptop")
	b := oidcSignedIn(t, a, m, "ana@example.com")
	clk.add(10 * time.Minute)
	b.call(req{method: http.MethodGet, path: "/signin/device?code=" + s.UserCode}).has(t, http.StatusNotFound, `name="code"`, "past its time")
	b.decide("approve", s.UserCode).has(t, http.StatusNotFound)
	pollDevice(a, s.DeviceCode).has(t, http.StatusBadRequest, "Sign-in did not finish. Start it again.")
}

func TestDeviceSignInIsApprovedByPeopleOnlyAndFromThePortalOnly(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	s := startDevice(t, a, "moor on laptop")
	b := oidcSignedIn(t, a, m, "ana@example.com")
	tok := b.mint("agent")
	service := req{method: http.MethodPost, path: "/signin/device/approve", form: url.Values{"code": {s.UserCode}}, headers: map[string]string{"Authorization": "Bearer " + tok}}
	a.do(service).has(t, http.StatusForbidden)
	b.decide("approve", s.UserCode, "Sec-Fetch-Site", "cross-site").has(t, http.StatusForbidden)
	pollDevice(a, s.DeviceCode).has(t, http.StatusAccepted)
}

func TestDeviceSignInSendsAVisitorToSignInAndBackToTheCode(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	s := startDevice(t, a, "moor on laptop")
	m.QueueUser(&mockoidc.MockUser{Subject: "u1", Email: "ana@example.com", EmailVerified: true})
	v := newBrowser(t, a)
	back := v.do(http.MethodGet, v.approve(v.toProvider("/signin/device?code="+s.UserCode).String()))
	if back.Code != http.StatusFound || back.Header().Get("Location") != "/signin/device?code="+s.UserCode {
		t.Fatalf("the sign-in came back %d to %q", back.Code, back.Header().Get("Location"))
	}
}

func TestDeviceSignInPageWithoutACodeAsksForIt(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	oidcSignedIn(t, a, m, "ana@example.com").call(req{method: http.MethodGet, path: "/signin/device"}).has(t, http.StatusOK, `name="code"`, "Type the code your terminal shows.")
}

func TestDeviceSignInRefusesALongName(t *testing.T) {
	t.Parallel()
	a, _, _ := oidcPortal(t)
	a.do(req{method: http.MethodPost, path: "/signin/device", json: true, body: `{"name":"` + strings.Repeat("x", 61) + `"}`}).has(t, http.StatusBadRequest)
}

// approvedToken is the session a command gets once ana approves its sign-in in the browser b.
func approvedToken(t *testing.T, a *app, b *browser) string {
	t.Helper()
	s := startDevice(t, a, "moor on laptop")
	b.decide("approve", s.UserCode).has(t, http.StatusOK)
	var tok struct{ Token string }
	if got := pollDevice(a, s.DeviceCode); got.code != http.StatusOK || json.Unmarshal([]byte(got.body), &tok) != nil || tok.Token == "" {
		t.Fatalf("the approved sign-in gave %d %s", got.code, got.body)
	}
	return tok.Token
}

func TestDeviceSignInIsNotApprovedByACommandsOwnSignIn(t *testing.T) {
	t.Parallel()
	a, m, _ := oidcPortal(t)
	b := oidcSignedIn(t, a, m, "ana@example.com")
	tok := approvedToken(t, a, b)
	s := startDevice(t, a, "moor on another laptop")
	const refused = "A command's own sign-in cannot approve another. Open this address in a browser where you signed in."
	for _, carried := range []map[string]string{{"Authorization": "Bearer " + tok}, {"Cookie": "__Host-moor_session=" + tok}} {
		a.do(req{method: http.MethodGet, path: "/signin/device?code=" + s.UserCode, headers: carried}).has(t, http.StatusForbidden, refused)
		for _, action := range []string{"approve", "refuse"} {
			a.do(req{method: http.MethodPost, path: "/signin/device/" + action, form: url.Values{"code": {s.UserCode}}, headers: carried}).
				has(t, http.StatusForbidden, refused)
		}
	}
	pollDevice(a, s.DeviceCode).has(t, http.StatusAccepted, "authorization_pending")
	a.do(asService(http.MethodGet, "/api/me", tok, "")).has(t, http.StatusOK, `"name":"ana@example.com"`)
	b.decide("approve", s.UserCode).has(t, http.StatusOK, "Sign-in approved")
	pollDevice(a, s.DeviceCode).has(t, http.StatusOK, `"login":"ana@example.com"`)
}
