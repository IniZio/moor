package githubtest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

// The client id and secret the fake's user authorization accepts.
const (
	ClientID     = "Iv1.fakeclient"
	ClientSecret = "fake-client-secret"
)

// User is a person the fake signs in, with the repositories they push to and those they only read.
type User struct {
	ID           int64
	Login, Name  string
	Repositories []string
	ReadOnly     []string
}

// identity is the fake's user authorization: who authorizes next, the codes waiting to be exchanged and the live tokens.
type identity struct {
	users     map[string]User
	next      string
	codes     map[string][2]string // code: login, PKCE challenge
	devices   map[string]*device
	access    map[string]string
	refresh   map[string]string
	pairOf    map[string]string // refresh token: its access token
	ends      map[string]time.Time
	n         int
	refreshes int
	revoked   []string
	// callbacks are the callback URLs the app lists, the first being the one an authorize with no redirect_uri uses; consent
	// shows the authorize page instead of approving at once, and deny makes the next authorize come back denied.
	callbacks               []string
	consent, deny           bool
	reposDown               bool
	accessLife, refreshLife time.Duration
}

// device is a device code: who approves it, and whether it has been polled, as a person approves after the first poll.
type device struct {
	login  string
	polled bool
}

// The defaults are GitHub's: access tokens of 8 hours and refresh tokens of about 6 months.
const (
	defaultCallback    = "http://portal.invalid/signin/callback"
	defaultAccessLife  = 8 * time.Hour
	defaultRefreshLife = 15897600 * time.Second
)

// FailRepositories makes the user's installations answer 503 while down holds, as a forge that does not answer.
func (f *Fake) FailRepositories(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.reposDown = down
}

// AddUser makes u a person the authorize page offers, the first added chosen by default, or replaces u.
func (f *Fake) AddUser(u User) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.users[u.Login] = u
	if f.id.next == "" {
		f.id.next = u.Login
	}
}

// SetCallback names the app's only callback URL, where the authorize page sends the person back.
func (f *Fake) SetCallback(u string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.callbacks = []string{u}
}

// AddCallback lists one more callback URL the app has, after those it has. An authorize may name any of them as its
// redirect_uri, and none other.
func (f *Fake) AddCallback(u string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.callbacks = append(f.id.callbacks, u)
}

// DenyNext makes the next authorize come back to its callback denied, as a person pressing Cancel on GitHub's page does,
// with the state it came with and no code. The authorize after it is as before.
func (f *Fake) DenyNext() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.deny = true
}

// callbackFor is where an authorize that names redirect_uri sends the person: that address when the app lists it, and when
// it names none the first one the app lists. A redirect_uri the app does not list has no callback.
func (f *Fake) callbackFor(redirect string) (string, bool) {
	if redirect == "" {
		return f.id.callbacks[0], true
	}
	return redirect, slices.Contains(f.id.callbacks, redirect)
}

// AskConsent makes authorize show a page where the person chooses who they are and authorizes or cancels.
func (f *Fake) AskConsent() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.consent = true
}

// SetTokenLives sets how long the access and refresh tokens issued from now on last.
func (f *Fake) SetTokenLives(access, refresh time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.accessLife, f.id.refreshLife = access, refresh
}

// SignInAs makes u the person the next authorize signs in.
func (f *Fake) SignInAs(u User) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.id.users[u.Login] = u
	f.id.next = u.Login
}

// Deauthorize drops every token of login, as a person revoking the app does, so a refresh is refused.
func (f *Fake) Deauthorize(login string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	f.deauthorize(login)
}

func (f *Fake) deauthorize(login string) {
	for _, m := range []map[string]string{f.id.access, f.id.refresh} {
		for t, who := range m {
			if who == login {
				delete(m, t)
			}
		}
	}
}

// Refreshes counts the refresh grants the fake answered with a new pair.
func (f *Fake) Refreshes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	return f.id.refreshes
}

// Revoked lists the access tokens revoked, oldest first.
func (f *Fake) Revoked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureIdentity()
	return append([]string(nil), f.id.revoked...)
}

func (f *Fake) ensureIdentity() {
	if f.id == nil {
		f.id = &identity{
			users: map[string]User{}, codes: map[string][2]string{}, devices: map[string]*device{}, access: map[string]string{}, refresh: map[string]string{},
			pairOf: map[string]string{}, ends: map[string]time.Time{}, callbacks: []string{defaultCallback},
			accessLife: defaultAccessLife, refreshLife: defaultRefreshLife,
		}
	}
}

// serveIdentity serves the authorize page, the token endpoint, the user, their installations and the token revoke.
func (f *Fake) serveIdentity(w http.ResponseWriter, r *http.Request, parts []string) bool {
	f.ensureIdentity()
	switch {
	case r.URL.Path == "/login/oauth/authorize":
		f.authorize(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/login/device/code":
		f.deviceCode(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/login/oauth/access_token":
		f.accessToken(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/user":
		if u, ok := f.bearer(w, r); ok {
			reply(w, http.StatusOK, map[string]any{"id": u.ID, "login": u.Login, "name": u.Name})
		}
	case r.Method == http.MethodGet && len(parts) >= 2 && parts[0] == "user" && parts[1] == "installations":
		f.userInstallations(w, r, parts)
	case r.Method == http.MethodDelete && len(parts) == 3 && parts[0] == "applications" && parts[2] == "token":
		f.revoke(w, r)
	default:
		return f.serveSignInControl(w, r)
	}
	return true
}

// serveSignInControl serves the test's side: the refreshes and revokes seen, and a person deauthorizing the app.
func (f *Fake) serveSignInControl(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/_fake/signin":
		reply(w, http.StatusOK, map[string]any{"refreshes": f.id.refreshes, "revoked": f.id.revoked})
	case r.Method == http.MethodPost && r.URL.Path == "/_fake/deauthorize":
		f.deauthorize(r.URL.Query().Get("login"))
		w.WriteHeader(http.StatusNoContent)
	default:
		return false
	}
	return true
}

// authorize shows the consent page and takes its answer, or approves the next person at once without consent.
func (f *Fake) authorize(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	q := r.Form
	if q.Get("client_id") != ClientID || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || len(f.id.users) == 0 {
		reply(w, http.StatusBadRequest, map[string]string{"message": "bad authorize request"})
		return
	}
	callback, listed := f.callbackFor(q.Get("redirect_uri"))
	if !listed {
		reply(w, http.StatusBadRequest, map[string]string{"message": "The redirect_uri is not associated with this application."})
		return
	}
	if f.id.consent && r.Method == http.MethodGet && !f.id.deny {
		f.consentPage(w, q)
		return
	}
	back := url.Values{"state": {q.Get("state")}}
	login := f.id.next
	if f.id.consent {
		login = q.Get("login")
	}
	_, known := f.id.users[login]
	switch {
	case f.id.deny || (f.id.consent && q.Get("decision") != "authorize"):
		f.id.deny = false
		back.Set("error", "access_denied")
		back.Set("error_description", "The user has denied your application access.")
	case !known:
		reply(w, http.StatusBadRequest, map[string]string{"message": "no such person"})
		return
	default:
		f.id.n++
		code := fmt.Sprintf("code-%d", f.id.n)
		f.id.codes[code] = [2]string{login, q.Get("code_challenge")}
		back.Set("code", code)
	}
	http.Redirect(w, r, callback+"?"+back.Encode(), http.StatusFound)
}

var consentPage = template.Must(template.New("consent").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Authorize moor (fake GitHub)</title>
<style>body{font:15px system-ui;max-width:28rem;margin:4rem auto}button{font:inherit;padding:.4rem 1rem;margin-right:.5rem}</style></head>
<body><h1>Authorize moor</h1><p>The fake GitHub. Choose who you are.</p>
<form method="post" action="/login/oauth/authorize">
{{range $k, $v := .Hidden}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<p><select name="login" aria-label="Person">{{range .Users}}<option value="{{.Login}}"{{if eq .Login $.Next}} selected{{end}}>{{.Login}} ({{.Name}})</option>{{end}}</select></p>
<p><button name="decision" value="authorize">Authorize</button><button name="decision" value="cancel">Cancel</button></p>
</form></body></html>
`))

func (f *Fake) consentPage(w http.ResponseWriter, q url.Values) {
	hidden := map[string]string{}
	for _, k := range []string{"client_id", "state", "redirect_uri", "code_challenge", "code_challenge_method"} {
		hidden[k] = q.Get(k)
	}
	users := make([]User, 0, len(f.id.users))
	for _, u := range f.id.users {
		users = append(users, u)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Login < users[j].Login })
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = consentPage.Execute(w, map[string]any{"Hidden": hidden, "Users": users, "Next": f.id.next})
}

func (f *Fake) accessToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.PostForm.Get("client_id") != ClientID || r.PostForm.Get("client_secret") != ClientSecret {
		reply(w, http.StatusOK, map[string]string{"error": "incorrect_client_credentials"})
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		f.codeGrant(w, r.PostForm)
	case "urn:ietf:params:oauth:grant-type:device_code":
		f.devicePoll(w, r.PostForm.Get("device_code"))
	case "refresh_token":
		old := r.PostForm.Get("refresh_token")
		login, ok := f.id.refresh[old]
		if !ok || f.ended(old) {
			reply(w, http.StatusOK, map[string]string{"error": "bad_refresh_token"})
			return
		}
		delete(f.id.refresh, old)
		delete(f.id.access, f.id.pairOf[old])
		f.id.refreshes++
		f.issue(w, login)
	default:
		reply(w, http.StatusOK, map[string]string{"error": "unsupported_grant_type"})
	}
}

// codeGrant answers the exchange of an authorize's code, once: the redirect_uri, when it is named, must be one the app lists,
// and the verifier must be the one the code's challenge came from.
func (f *Fake) codeGrant(w http.ResponseWriter, form url.Values) {
	if _, listed := f.callbackFor(form.Get("redirect_uri")); !listed {
		reply(w, http.StatusOK, map[string]string{"error": "redirect_uri_mismatch", "error_description": "The redirect_uri does not match a callback URL of this application."})
		return
	}
	got, ok := f.id.codes[form.Get("code")]
	delete(f.id.codes, form.Get("code"))
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != got[1] {
		reply(w, http.StatusOK, map[string]string{"error": "bad_verification_code"})
		return
	}
	f.issue(w, got[0])
}

// deviceCode starts a device flow that the next person approves after the first poll.
func (f *Fake) deviceCode(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.PostForm.Get("client_id") != ClientID || len(f.id.users) == 0 {
		reply(w, http.StatusBadRequest, map[string]string{"error": "bad device code request"})
		return
	}
	f.id.n++
	code := fmt.Sprintf("device-%d", f.id.n)
	f.id.devices[code] = &device{login: f.id.next}
	reply(w, http.StatusOK, map[string]any{
		"device_code": code, "user_code": fmt.Sprintf("FAKE-%04d", f.id.n), "verification_uri": "http://" + r.Host + "/login/device",
		"expires_in": 900, "interval": 0,
	})
}

func (f *Fake) devicePoll(w http.ResponseWriter, code string) {
	d, ok := f.id.devices[code]
	switch {
	case !ok:
		reply(w, http.StatusOK, map[string]string{"error": "expired_token"})
	case !d.polled:
		d.polled = true
		reply(w, http.StatusOK, map[string]string{"error": "authorization_pending"})
	default:
		delete(f.id.devices, code)
		f.issue(w, d.login)
	}
}

// issue answers a new pair for login, each token ending after its life.
func (f *Fake) issue(w http.ResponseWriter, login string) {
	f.id.n++
	access, refresh := fmt.Sprintf("ghu_fake_%d", f.id.n), fmt.Sprintf("ghr_fake_%d", f.id.n)
	f.id.access[access], f.id.refresh[refresh], f.id.pairOf[refresh] = login, login, access
	now := time.Now()
	f.id.ends[access], f.id.ends[refresh] = now.Add(f.id.accessLife), now.Add(f.id.refreshLife)
	reply(w, http.StatusOK, map[string]any{
		"access_token": access, "expires_in": int64(f.id.accessLife.Seconds()), "refresh_token": refresh,
		"refresh_token_expires_in": int64(f.id.refreshLife.Seconds()), "scope": "", "token_type": "bearer",
	})
}

func (f *Fake) ended(token string) bool { return !time.Now().Before(f.id.ends[token]) }

func (f *Fake) bearer(w http.ResponseWriter, r *http.Request) (User, bool) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	login, ok := f.id.access[token]
	if !ok || f.ended(token) {
		reply(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return User{}, false
	}
	return f.id.users[login], true
}

// installations answers the user's installations, one when they reach any repository, and that installation's repositories.
func installations(w http.ResponseWriter, u User, parts []string) {
	if len(parts) == 2 {
		list := []map[string]any{}
		if len(u.Repositories)+len(u.ReadOnly) > 0 {
			list = append(list, map[string]any{"id": 4242})
		}
		reply(w, http.StatusOK, map[string]any{"total_count": len(list), "installations": list})
		return
	}
	repos := []map[string]any{}
	for _, name := range u.Repositories {
		repos = append(repos, map[string]any{"full_name": name, "permissions": map[string]bool{"pull": true, "push": true}})
	}
	for _, name := range u.ReadOnly {
		repos = append(repos, map[string]any{"full_name": name, "permissions": map[string]bool{"pull": true, "push": false}})
	}
	reply(w, http.StatusOK, map[string]any{"total_count": len(repos), "repositories": repos})
}

func (f *Fake) userInstallations(w http.ResponseWriter, r *http.Request, parts []string) {
	u, ok := f.bearer(w, r)
	switch {
	case ok && f.id.reposDown:
		reply(w, http.StatusServiceUnavailable, map[string]string{"message": "Service Unavailable"})
	case ok:
		installations(w, u, parts)
	}
}

func (f *Fake) revoke(w http.ResponseWriter, r *http.Request) {
	if id, secret, ok := r.BasicAuth(); !ok || id != ClientID || secret != ClientSecret {
		reply(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	var in struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error()})
		return
	}
	if _, ok := f.id.access[in.AccessToken]; !ok {
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	delete(f.id.access, in.AccessToken)
	f.id.revoked = append(f.id.revoked, in.AccessToken)
	w.WriteHeader(http.StatusNoContent)
}
