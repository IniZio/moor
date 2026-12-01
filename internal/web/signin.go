package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SignIn is the portal's own sign-in through the forge. With it the portal reads no identity header.
type SignIn interface {
	Begin(ctx context.Context, returnTo string) (state, authorizeURL string, err error)
	Finish(ctx context.Context, cookieState, state, code string) (session, returnTo string, err error)
	Resolve(ctx context.Context, session string) (domain.ForgeAccount, error)
	SignOut(ctx context.Context, session string) error
	// Sight is what the person sees, from their repositories through the app.
	Sight(ctx context.Context, a domain.ForgeAccount) (domain.Sight, error)
}

const (
	sessionCookie = "__Host-moor_session"
	stateCookie   = "__Host-moor_signin"
	stateMaxAge   = 10 * 60
	sessionMaxAge = 30 * 24 * 60 * 60
	noRepository  = "You have no access to a repository the moor app is installed on."
)

type accountKey struct{}

func accountOf(ctx context.Context) (domain.ForgeAccount, bool) {
	a, ok := ctx.Value(accountKey{}).(domain.ForgeAccount)
	return a, ok
}

// shownName is the login of a person signed in here, or the person as the header named them.
func shownName(ctx context.Context) string {
	if a, ok := accountOf(ctx); ok {
		return a.Login
	}
	return string(personOf(ctx))
}

// personSource reads the person from the session with a SignIn, and from the user header without one. With a SignIn
// no header is read at all.
func (c *Config) personSource(deps Deps) error {
	if deps.SignIn != nil {
		c.UserHeader = ""
		return nil
	}
	if c.UserHeader == "" {
		return errors.New("web: the name of the user header is not set")
	}
	return nil
}

func (s *server) signInRoutes(r chi.Router, guard func(http.Handler) http.Handler) {
	if s.deps.SignIn == nil {
		return
	}
	r.Get("/signin/start", s.signInStart)
	r.Get("/signin/callback", s.signInCallback)
	r.With(guard).Post("/signout", s.signOut)
}

// session reads the person from the session cookie.
func (s *server) session(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			s.signedOut(w, r, http.StatusUnauthorized, "")
			return
		}
		a, err := s.deps.SignIn.Resolve(r.Context(), c.Value)
		var sight domain.Sight
		if err == nil {
			sight, err = s.deps.SignIn.Sight(r.Context(), a)
		}
		if errors.Is(err, domain.ErrSignedOut) {
			setCookie(w, sessionCookie, "", -1)
			s.signedOut(w, r, http.StatusUnauthorized, "")
			return
		}
		if err != nil {
			serverError(w, r, err)
			return
		}
		ctx := context.WithValue(context.WithValue(r.Context(), personKey{}, a.Key()), accountKey{}, a)
		ctx = context.WithValue(ctx, sightKey{}, sight)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// signedOut answers a browser asking for a page with the sign-in page, which comes back to that page, and anything
// else with the bare status.
func (s *server) signedOut(w http.ResponseWriter, r *http.Request, status int, note string) {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") || apiPath(r.URL.Path) {
		http.Error(w, "sign in first", status)
		return
	}
	ret := r.URL.RequestURI()
	if strings.HasPrefix(r.URL.Path, "/signin/") {
		ret = "/"
	}
	render(w, r, status, signInPage(page{Org: s.cfg.OrgName}, "/signin/start?"+url.Values{"return": {ret}}.Encode(), note))
}

func (s *server) signInStart(w http.ResponseWriter, r *http.Request) {
	ret := r.URL.Query().Get("return")
	if ret == "" {
		ret = "/"
	}
	if !localPath(ret) {
		http.Error(w, "the return path must be a path on this portal", http.StatusBadRequest)
		return
	}
	state, to, err := s.deps.SignIn.Begin(r.Context(), ret)
	if err != nil {
		serverError(w, r, err)
		return
	}
	setCookie(w, stateCookie, state, stateMaxAge)
	http.Redirect(w, r, to, http.StatusFound)
}

func (s *server) signInCallback(w http.ResponseWriter, r *http.Request) {
	var cookieState string
	if c, err := r.Cookie(stateCookie); err == nil {
		cookieState = c.Value
	}
	setCookie(w, stateCookie, "", -1)
	q := r.URL.Query()
	session, ret, err := s.deps.SignIn.Finish(r.Context(), cookieState, q.Get("state"), q.Get("code"))
	switch {
	case errors.Is(err, domain.ErrNoRepository):
		s.signedOut(w, r, http.StatusForbidden, noRepository)
	case errors.Is(err, domain.ErrSignInState), errors.Is(err, domain.ErrTokenRefused):
		s.signedOut(w, r, http.StatusBadRequest, "Sign-in did not finish. Start it again.")
	case err != nil:
		serverError(w, r, err)
	default:
		setCookie(w, sessionCookie, session, sessionMaxAge)
		http.Redirect(w, r, ret, http.StatusFound)
	}
}

func (s *server) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.deps.SignIn.SignOut(r.Context(), c.Value); err != nil {
			serverError(w, r, err)
			return
		}
	}
	setCookie(w, sessionCookie, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

// localPath tells whether p is a path on this portal, never another site's address.
func localPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || strings.ContainsFunc(p, unicode.IsControl) {
		return false
	}
	u, err := url.Parse(p)
	return err == nil && u.Scheme == "" && u.Host == ""
}
