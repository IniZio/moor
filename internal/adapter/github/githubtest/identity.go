package githubtest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The client id and secret the fake's user authorization accepts.
const (
	ClientID     = "Iv1.fakeclient"
	ClientSecret = "fake-client-secret"
)

// User is a person the fake signs in. Repositories are those they reach through the app.
type User struct {
	ID           int64
	Login, Name  string
	Repositories []string
}

// identity is the fake's user authorization: who authorizes next, the codes waiting to be exchanged and the live tokens.
type identity struct {
	users     map[string]User
	next      string
	codes     map[string][2]string // code: login, PKCE challenge
	access    map[string]string
	refresh   map[string]string
	pairOf    map[string]string // refresh token: its access token
	n         int
	refreshes int
	revoked   []string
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
		f.id = &identity{users: map[string]User{}, codes: map[string][2]string{}, access: map[string]string{}, refresh: map[string]string{}, pairOf: map[string]string{}}
	}
}

// serveIdentity serves the authorize page, the token endpoint, the user, their installations and the token revoke.
func (f *Fake) serveIdentity(w http.ResponseWriter, r *http.Request, parts []string) bool {
	f.ensureIdentity()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/login/oauth/authorize":
		f.authorize(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/login/oauth/access_token":
		f.accessToken(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/user":
		if u, ok := f.bearer(w, r); ok {
			reply(w, http.StatusOK, map[string]any{"id": u.ID, "login": u.Login, "name": u.Name})
		}
	case r.Method == http.MethodGet && len(parts) >= 2 && parts[0] == "user" && parts[1] == "installations":
		if u, ok := f.bearer(w, r); ok {
			installations(w, u, parts)
		}
	case r.Method == http.MethodDelete && len(parts) == 3 && parts[0] == "applications" && parts[2] == "token":
		f.revoke(w, r)
	default:
		return false
	}
	return true
}

func (f *Fake) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != ClientID || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || f.id.next == "" {
		reply(w, http.StatusBadRequest, map[string]string{"message": "bad authorize request"})
		return
	}
	f.id.n++
	code := fmt.Sprintf("code-%d", f.id.n)
	f.id.codes[code] = [2]string{f.id.next, q.Get("code_challenge")}
	back := url.Values{"code": {code}, "state": {q.Get("state")}}
	http.Redirect(w, r, "http://portal.invalid/signin/callback?"+back.Encode(), http.StatusFound)
}

func (f *Fake) accessToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.PostForm.Get("client_id") != ClientID || r.PostForm.Get("client_secret") != ClientSecret {
		reply(w, http.StatusOK, map[string]string{"error": "incorrect_client_credentials"})
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		got, ok := f.id.codes[r.PostForm.Get("code")]
		delete(f.id.codes, r.PostForm.Get("code"))
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != got[1] {
			reply(w, http.StatusOK, map[string]string{"error": "bad_verification_code"})
			return
		}
		f.issue(w, got[0])
	case "refresh_token":
		old := r.PostForm.Get("refresh_token")
		login, ok := f.id.refresh[old]
		if !ok {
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

// issue answers a new pair for login: an access token of 8 hours and a refresh token of about 6 months, as GitHub's.
func (f *Fake) issue(w http.ResponseWriter, login string) {
	f.id.n++
	access, refresh := fmt.Sprintf("ghu_fake_%d", f.id.n), fmt.Sprintf("ghr_fake_%d", f.id.n)
	f.id.access[access], f.id.refresh[refresh], f.id.pairOf[refresh] = login, login, access
	reply(w, http.StatusOK, map[string]any{
		"access_token": access, "expires_in": 28800, "refresh_token": refresh, "refresh_token_expires_in": 15897600, "token_type": "bearer",
	})
}

func (f *Fake) bearer(w http.ResponseWriter, r *http.Request) (User, bool) {
	login, ok := f.id.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		reply(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return User{}, false
	}
	return f.id.users[login], true
}

// installations answers the user's installations, one when they reach any repository, and that installation's repositories.
func installations(w http.ResponseWriter, u User, parts []string) {
	if len(parts) == 2 {
		list := []map[string]any{}
		if len(u.Repositories) > 0 {
			list = append(list, map[string]any{"id": 4242})
		}
		reply(w, http.StatusOK, map[string]any{"total_count": len(list), "installations": list})
		return
	}
	repos := []map[string]any{}
	for _, name := range u.Repositories {
		repos = append(repos, map[string]any{"full_name": name})
	}
	reply(w, http.StatusOK, map[string]any{"total_count": len(repos), "repositories": repos})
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
