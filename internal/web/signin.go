package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SignIn is the portal's own sign-in, through the forge or an OpenID provider. With it the portal reads no identity
// header.
type SignIn interface {
	// Begin gives the value of the browser's state cookie and the address to send it to.
	Begin(ctx context.Context, returnTo string) (state, authorizeURL string, err error)
	Finish(ctx context.Context, cookieState, state, code string) (session, returnTo string, err error)
	// Resolve gives who a session belongs to, and domain.ErrSignedOut for no live session.
	Resolve(ctx context.Context, session string) (Signed, error)
	// SignOut ends the session and gives where the browser goes next.
	SignOut(ctx context.Context, session string) (string, error)
}

// Devices is the device flow of the command line, whose session id is its bearer token. A SignIn may offer it.
type Devices interface {
	DeviceStart(ctx context.Context) (domain.Device, error)
	DeviceFinish(ctx context.Context, code string) (string, domain.ForgeAccount, error)
}

// Bearers is a SignIn whose provider also issues access tokens for /mcp, so a person's own agent signs in through the
// provider and holds no moor token.
type Bearers interface {
	// ResolveBearer gives who an access token was issued for, and domain.ErrSignedOut for one that is not valid.
	ResolveBearer(ctx context.Context, token string) (Signed, error)
	// Authority is the provider's issuer and the scopes an agent asks it for.
	Authority() (issuer string, scopes []string)
}

// Signed is who a session belongs to: the person, their forge account when they signed in through the forge, and
// what they see. Approved says an approval on the portal handed the session to a command.
type Signed struct {
	Person   domain.Person
	Account  *domain.ForgeAccount
	Sight    domain.Sight
	Approved bool
}

func (sg Signed) scope() personScope {
	return personScope{person: sg.Person, account: sg.Account, sight: sg.Sight, approved: sg.Approved}
}

const (
	sessionCookie = "__Host-moor_session"
	stateCookie   = "__Host-moor_signin"
	stateMaxAge   = 10 * 60
	sessionMaxAge = 30 * 24 * 60 * 60
	noRepository  = "You have no access to a repository moor is installed on. Ask an organisation owner to add the moor app to one of yours."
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
	return personNames{}.of(personOf(ctx))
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

// OIDCCallbackPath is where the OpenID provider sends the browser back: oauth2-proxy's callback, so a client
// registered for the proxy keeps working unchanged.
const OIDCCallbackPath = "/oauth2/callback"

// SignedOutPath is where a person lands after signing out of a portal that signs in straight at the provider: a page
// that needs no session and does not send the browser on to the provider.
const SignedOutPath = "/signed-out"

// signedOutPage says the person is signed out, with a button to sign in again.
func (s *server) signedOutPage(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, signInPage(page{Org: s.cfg.OrgName, Build: s.cfg.Build}, "/signin/start?return=/", "", true))
}

func (s *server) signInRoutes(r chi.Router, guard func(http.Handler) http.Handler) {
	if s.deps.SignIn == nil {
		return
	}
	r.Get("/signin/start", s.signInStart)
	r.Get("/signin/callback", s.signInCallback)
	if s.cfg.DirectSignIn {
		r.Get(SignedOutPath, s.signedOutPage)
		r.Get(OIDCCallbackPath, s.signInCallback)
	}
	if d, ok := s.deps.SignIn.(Devices); ok {
		r.Post("/signin/device", func(w http.ResponseWriter, r *http.Request) {
			started, err := d.DeviceStart(r.Context())
			writeDevice(w, r, started, err)
		})
		r.Post("/signin/device/token", func(w http.ResponseWriter, r *http.Request) {
			deviceToken(w, r, func(ctx context.Context, code string) (string, string, error) {
				session, a, err := d.DeviceFinish(ctx, code)
				return session, a.Login, err //nolint:wrapcheck // the sign-in names what failed
			})
		})
	}
	if a, ok := s.deps.SignIn.(Approvals); ok {
		s.approvalRoutes(r, guard, a)
	}
	r.With(guard).Post("/signout", s.signOut)
}

// sessionOf is the session id of the browser's cookie, or the command line's bearer token.
func sessionOf(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		return c.Value
	}
	value, _ := bearerOf(r)
	return value
}

// session reads the person from the session cookie or bearer token.
func (s *server) session(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := sessionOf(r)
		if value == "" {
			s.signedOut(w, r, http.StatusUnauthorized, "")
			return
		}
		sg, err := s.deps.SignIn.Resolve(r.Context(), value)
		if errors.Is(err, domain.ErrSignedOut) {
			setCookie(w, sessionCookie, "", -1)
			s.signedOut(w, r, http.StatusUnauthorized, "")
			return
		}
		if err != nil {
			serverError(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(sg.scope().in(r.Context())))
	})
}

// signedOut answers a browser asking for a page with the sign-in page, which comes back to that page, and anything
// else with the bare status. With DirectSignIn the browser goes straight to the provider instead, and a refused
// sign-in reads as bare text.
func (s *server) signedOut(w http.ResponseWriter, r *http.Request, status int, note string) {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") || apiPath(r.URL.Path) {
		http.Error(w, "sign in first", status)
		return
	}
	ret := r.URL.RequestURI()
	if (strings.HasPrefix(r.URL.Path, "/signin/") && r.URL.Path != devicePagePath) || r.URL.Path == OIDCCallbackPath {
		ret = "/"
	}
	switch {
	case s.cfg.DirectSignIn && note == "":
		s.beginSignIn(w, r, ret)
	case s.cfg.DirectSignIn:
		http.Error(w, note, status)
	default:
		render(w, r, status, signInPage(page{Org: s.cfg.OrgName, Build: s.cfg.Build}, "/signin/start?"+url.Values{"return": {ret}}.Encode(), note, false))
	}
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
	s.beginSignIn(w, r, ret)
}

// beginSignIn sends the browser to sign in, keeping the state in a cookie, to come back to ret.
func (s *server) beginSignIn(w http.ResponseWriter, r *http.Request, ret string) {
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
	to := "/"
	if value := sessionOf(r); value != "" {
		var err error
		if to, err = s.deps.SignIn.SignOut(r.Context(), value); err != nil {
			serverError(w, r, err)
			return
		}
	}
	setCookie(w, sessionCookie, "", -1)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func writeDevice(w http.ResponseWriter, r *http.Request, d domain.Device, err error) {
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := map[string]any{
		"device_code": d.Code, "user_code": d.UserCode, "verification_uri": d.VerifyURL,
		"interval": int(d.Interval.Seconds()), "expires_in": int(d.ExpiresIn.Seconds()),
	}
	if d.VerifyComplete != "" {
		out["verification_uri_complete"] = d.VerifyComplete
	}
	writeJSON(w, http.StatusOK, out)
}

// deviceToken polls the device flow once for the command line: 202 while the person has not approved, then the token.
func deviceToken(w http.ResponseWriter, r *http.Request, finish func(context.Context, string) (string, string, error)) {
	var in struct {
		DeviceCode string `json:"device_code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || in.DeviceCode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Send the device_code as JSON."})
		return
	}
	session, login, err := finish(r.Context(), in.DeviceCode)
	writeFinished(w, r, err, signInEnds, map[string]string{"token": session, "login": login})
}

// approvalEnds is what a command reads when its approval ends with no answer: past its time or refused.
type approvalEnds struct{ late, refused string }

var (
	signInEnds = approvalEnds{late: "Sign-in did not finish. Start it again.", refused: "The sign-in was refused in the browser."}
	hostEnds   = approvalEnds{late: "The approval ran out of time. Run the line again.", refused: "The host was refused in the browser."}
)

// writeFinished answers a device poll: 202 while the person has not decided, a refusal, or done once decided.
func writeFinished(w http.ResponseWriter, r *http.Request, err error, ends approvalEnds, done any) {
	switch {
	case errors.Is(err, domain.ErrDevicePending):
		writeJSON(w, http.StatusAccepted, map[string]string{"error": "authorization_pending"})
	case errors.Is(err, domain.ErrNoRepository):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": noRepository})
	case errors.Is(err, domain.ErrTokenRefused):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ends.late})
	case errors.Is(err, domain.ErrDeviceRefused):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": ends.refused})
	case err != nil:
		serverError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, done)
	}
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
