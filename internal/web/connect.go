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
	// PersonOf is the person an account is linked to, and false when nobody linked it.
	PersonOf(ctx context.Context, a domain.Account) (domain.Person, bool, error)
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
	msgSignedInGitHub   = "You signed in with GitHub, so that account is already connected."
	// msgTakenAccount names nobody, so a person learns no other person's name or email from it.
	msgTakenAccount = "That GitHub account is connected to another person here. They can disconnect it under Your keys."
	takenQuery      = "github"
	takenValue      = "taken"
)

// gitHubView is the GitHub account row of Your keys. Offer is the address that starts a connect, empty when the portal
// cannot connect one. SignedIn says the person is their GitHub account, so there is nothing to connect or drop. Taken
// says the account they asked for, or signed in with, is linked to another person.
type gitHubView struct {
	Accounts []domain.Account
	Offer    string
	SignedIn bool
	Taken    bool
}

func (s *server) gitHubOf(r *http.Request) (gitHubView, error) {
	who := personOf(r.Context())
	if who.Kind() == domain.PersonForge {
		return s.signedInGitHubOf(r)
	}
	if s.deps.Connect == nil {
		return gitHubView{}, nil
	}
	linked, err := s.deps.Connect.Linked(r.Context(), who)
	if err != nil {
		return gitHubView{}, err //nolint:wrapcheck // the service names what it read
	}
	return gitHubView{Accounts: linked, Offer: connectPath + "?" + url.Values{"return": {connectBack}}.Encode(), Taken: r.URL.Query().Get(takenQuery) == takenValue}, nil
}

// signedInGitHubOf is the row of a person signed in with GitHub. They are the account they signed in with, so the row
// names it whether or not a link row exists yet: a session from before the accounts table has none until the person
// signs in again. It says Taken only when another person holds the account.
func (s *server) signedInGitHubOf(r *http.Request) (gitHubView, error) {
	v := gitHubView{SignedIn: true}
	a, ok := accountOf(r.Context())
	if !ok {
		return v, nil
	}
	mine := domain.GitHubAccount(a)
	v.Accounts = []domain.Account{mine}
	if s.deps.Connect == nil {
		return v, nil
	}
	holder, held, err := s.deps.Connect.PersonOf(r.Context(), mine)
	if err != nil {
		return gitHubView{}, err //nolint:wrapcheck // the service names what it read
	}
	if held && holder != personOf(r.Context()) {
		v.Accounts, v.Taken = nil, true
	}
	return v, nil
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

// refuseSignedInGitHub refuses a connect to a person signed in with GitHub, whose account is linked by the sign-in.
func refuseSignedInGitHub(w http.ResponseWriter, r *http.Request) bool {
	if personOf(r.Context()).Kind() != domain.PersonForge {
		return false
	}
	refusal(w, r, http.StatusBadRequest, msgSignedInGitHub)
	return true
}

func (s *server) connectStart(w http.ResponseWriter, r *http.Request) {
	if refuseSignedInGitHub(w, r) {
		return
	}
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
	if refuseSignedInGitHub(w, r) {
		return
	}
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
	case errors.Is(err, domain.ErrAccountTaken):
		http.Redirect(w, r, connectBack+"?"+url.Values{takenQuery: {takenValue}}.Encode(), http.StatusFound)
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
