package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// Connect links a person's GitHub account to them, so a comment they write on GitHub is theirs: the GitHub App's user
// authorization, then one row for the account GitHub names. Left nil, Your keys says connecting is not set up.
type Connect interface {
	// Begin gives the value of the browser's cookie for the connect and the address to send the browser to.
	Begin(ctx context.Context, who domain.Person, returnTo string) (cookie, authorizeURL string, err error)
	// Finish takes GitHub's answer for who, and gives the account it linked and the path the connect began for.
	Finish(ctx context.Context, who domain.Person, cookie, state, code string) (domain.Account, string, error)
	Linked(ctx context.Context, who domain.Person) ([]domain.Account, error)
	// Disconnect drops a GitHub account's link, and gives domain.ErrNotFound when it is not who's.
	Disconnect(ctx context.Context, who domain.Person, id string) error
}

const (
	connectPath = "/connect/github"
	// ConnectCallbackPath is where GitHub sends the browser back to, which the App lists as a callback URL.
	ConnectCallbackPath = connectPath + "/callback"
	connectCookie       = "__Host-moor_connect"
	connectBack         = "/settings/keys"
	msgConnectFail      = "Connecting GitHub did not finish. Start it again from Your keys."
)

// gitHubView is the GitHub account row of Your keys. Offer is the address that starts a connect, empty when the portal
// cannot connect one. SignedIn says the person is their GitHub account, so there is nothing to connect or drop.
type gitHubView struct {
	Accounts []domain.Account
	Offer    string
	SignedIn bool
}

func (s *server) gitHubOf(r *http.Request) (gitHubView, error) {
	who := personOf(r.Context())
	if who.Kind() == domain.PersonForge {
		v := gitHubView{SignedIn: true}
		if a, ok := accountOf(r.Context()); ok {
			v.Accounts = []domain.Account{domain.GitHubAccount(a)}
		}
		return v, nil
	}
	if s.deps.Connect == nil {
		return gitHubView{}, nil
	}
	linked, err := s.deps.Connect.Linked(r.Context(), who)
	if err != nil {
		return gitHubView{}, err //nolint:wrapcheck // the service names what it read
	}
	return gitHubView{Accounts: linked, Offer: connectPath + "?" + url.Values{"return": {connectBack}}.Encode()}, nil
}

// connectRoutes are the routes that link and drop a person's GitHub account. Without a Connect the portal serves none.
func (s *server) connectRoutes(r chi.Router) {
	if s.deps.Connect == nil {
		return
	}
	r.Get(connectPath, s.connectStart)
	r.Get(ConnectCallbackPath, s.connectCallback)
	r.Delete("/api/me/github/{id}", s.disconnectGitHub)
}

func (s *server) connectStart(w http.ResponseWriter, r *http.Request) {
	ret := r.URL.Query().Get("return")
	if ret == "" {
		ret = connectBack
	}
	if !localPath(ret) {
		http.Error(w, "the return path must be a path on this portal", http.StatusBadRequest)
		return
	}
	cookie, to, err := s.deps.Connect.Begin(r.Context(), personOf(r.Context()), ret)
	if err != nil {
		serverError(w, r, err)
		return
	}
	setCookie(w, connectCookie, cookie, stateMaxAge)
	http.Redirect(w, r, to, http.StatusFound)
}

func (s *server) connectCallback(w http.ResponseWriter, r *http.Request) {
	var cookie string
	if c, err := r.Cookie(connectCookie); err == nil {
		cookie = c.Value
	}
	setCookie(w, connectCookie, "", -1)
	q := r.URL.Query()
	_, ret, err := s.deps.Connect.Finish(r.Context(), personOf(r.Context()), cookie, q.Get("state"), q.Get("code"))
	switch {
	case errors.Is(err, domain.ErrSignInState), errors.Is(err, domain.ErrTokenRefused):
		refusal(w, r, http.StatusBadRequest, msgConnectFail)
	case err != nil:
		serverError(w, r, err)
	default:
		http.Redirect(w, r, ret, http.StatusFound)
	}
}

func (s *server) disconnectGitHub(w http.ResponseWriter, r *http.Request) {
	who, id := personOf(r.Context()), chi.URLParam(r, "id")
	if who.Kind() == domain.PersonForge {
		refusal(w, r, http.StatusBadRequest, "You signed in with this GitHub account. Sign out to leave it.")
		return
	}
	err := s.deps.Connect.Disconnect(r.Context(), who, id)
	if errors.Is(err, domain.ErrNotFound) {
		refusal(w, r, http.StatusNotFound, "That GitHub account is not connected to you. Reload the page.")
		return
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, map[string]any{"disconnected": id})
		return
	}
	v, err := s.gitHubOf(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, yourGitHubSaved(v, "Disconnected GitHub account "+id+"."))
}
