package github_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
)

const connectCallback = "https://portal.example.com/connect/github/callback"

// userAuthorization is GitHub's web application flow as its reference gives it: a token endpoint that answers the code
// it was given with the client's own, and the user the token belongs to. It keeps the form the exchange sent.
type userAuthorization struct {
	form url.Values
	auth string
}

func (u *userAuthorization) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		u.form = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_proof", "token_type": "bearer", "scope": ""})
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		u.auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1234, "login": "kai"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestTheAuthorizeAddressNamesTheCallbackWhenTheAppHasMoreThanOne(t *testing.T) {
	t.Parallel()
	id, err := github.NewIdentity(github.IdentityConfig{ClientID: "Iv1.app", ClientSecret: "s", WebURL: "https://github.com", APIBase: "https://api.github.com", RedirectURL: connectCallback})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(id.AuthorizeURL("the-state", "the-challenge"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "github.com" || u.Path != "/login/oauth/authorize" {
		t.Errorf("authorize at %s%s", u.Host, u.Path)
	}
	for k, want := range map[string]string{"client_id": "Iv1.app", "redirect_uri": connectCallback, "state": "the-state", "code_challenge": "the-challenge", "code_challenge_method": "S256"} {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestTheSignInKeepsTheCallbackTheAppListsFirst(t *testing.T) {
	t.Parallel()
	id, err := github.NewIdentity(github.IdentityConfig{ClientID: "Iv1.app", ClientSecret: "s", WebURL: "https://github.com", APIBase: "https://api.github.com"})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(id.AuthorizeURL("s", "c"))
	if u.Query().Has("redirect_uri") {
		t.Errorf("a sign-in with no callback of its own names one: %s", u)
	}
}

func TestTheCodeIsExchangedWithTheCallbackAndTheVerifierAndTheUserIsTheOneTheTokenReads(t *testing.T) {
	t.Parallel()
	var ua userAuthorization
	srv := ua.server(t)
	id, err := github.NewIdentity(github.IdentityConfig{ClientID: "Iv1.app", ClientSecret: "the-secret", WebURL: srv.URL, APIBase: srv.URL, RedirectURL: connectCallback})
	if err != nil {
		t.Fatal(err)
	}
	pair, err := id.Exchange(context.Background(), "the-code", "the-verifier")
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"client_id": "Iv1.app", "client_secret": "the-secret", "code": "the-code", "code_verifier": "the-verifier", "redirect_uri": connectCallback, "grant_type": "authorization_code"} {
		if got := ua.form.Get(k); got != want {
			t.Errorf("the exchange sent %s = %q, want %q", k, got, want)
		}
	}
	me, err := id.Me(context.Background(), pair.Access)
	if err != nil {
		t.Fatal(err)
	}
	if ua.auth != "Bearer ghu_proof" || me.ID != "1234" || me.Login != "kai" {
		t.Errorf("Me = %+v with %q", me, ua.auth)
	}
}

func TestARefreshDoesNotCarryTheCallback(t *testing.T) {
	t.Parallel()
	var ua userAuthorization
	srv := ua.server(t)
	id, err := github.NewIdentity(github.IdentityConfig{ClientID: "Iv1.app", ClientSecret: "s", WebURL: srv.URL, APIBase: srv.URL, RedirectURL: connectCallback})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := id.Refresh(context.Background(), domain.UserTokens{Refresh: "ghr_old"}); err != nil {
		t.Fatal(err)
	}
	if ua.form.Has("redirect_uri") {
		t.Errorf("a refresh names a callback: %v", ua.form)
	}
}
