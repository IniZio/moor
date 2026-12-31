package signin

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/IniZio/moor/internal/domain"
)

// oidcSessionLife is how long an OIDC sign-in lasts before the browser goes back to the provider, as long as
// oauth2-proxy's cookie lasted.
const oidcSessionLife = 7 * 24 * time.Hour

// OIDCConfig names an OpenID provider and the portal as its client. ClientSecret is empty for a public client, which
// PKCE alone protects. RedirectURL is the portal's callback. Resource is the address access tokens are issued for, the
// portal's MCP server. Left empty, no access token is taken.
type OIDCConfig struct {
	Issuer, ClientID, ClientSecret, RedirectURL, Resource string
}

// OIDC signs people in through an OpenID provider with the authorization code and PKCE. It stores only the person's
// name: the pending sign-in and the session are sealed cookies, and the person is the email the provider vouches for. It reads
// the provider's discovery document at the first sign-in, so the portal starts while the provider is away.
type OIDC struct {
	cfg   OIDCConfig
	box   Sealer
	names Names
	now   func() time.Time

	mu sync.Mutex
	p  *provider

	bearers bearers
}

// provider is what the discovery document gave.
type provider struct {
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	access   *oidc.IDTokenVerifier
	info     *oidc.Provider
}

// Names keeps the name each sign-in gives a person, empty for none.
type Names interface {
	SaveName(ctx context.Context, p domain.Person, name string) error
}

func NewOIDC(cfg OIDCConfig, box Sealer, names Names, now func() time.Time) *OIDC {
	return &OIDC{cfg: cfg, box: box, names: names, now: now}
}

// provider reads the discovery document once it has been read without error.
func (o *OIDC) provider(ctx context.Context) (*provider, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.p != nil {
		return o.p, nil
	}
	ctx = context.WithoutCancel(ctx)
	p, err := oidc.NewProvider(ctx, o.cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("read the OIDC provider %s: %w", o.cfg.Issuer, err)
	}
	o.p = &provider{
		oauth: oauth2.Config{
			ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, RedirectURL: o.cfg.RedirectURL,
			Endpoint: p.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
		},
		verifier: p.VerifierContext(ctx, &oidc.Config{ClientID: o.cfg.ClientID, Now: o.now}),
		access:   p.VerifierContext(ctx, &oidc.Config{ClientID: o.cfg.Resource, Now: o.now}),
		info:     p,
	}
	return o.p, nil
}

// Issuer names the provider.
func (o *OIDC) Issuer() string { return o.cfg.Issuer }

// pending is a sign-in sent to the provider, sealed in the browser's state cookie.
type pending struct {
	Kind     string    `json:"k"`
	State    string    `json:"s"`
	Verifier string    `json:"v"`
	Return   string    `json:"r"`
	At       time.Time `json:"t"`
}

// session is a person signed in, sealed in the browser's session cookie. Approved marks a session an approval handed
// a command rather than one the provider's sign-in gave, so that it cannot approve a sign-in that outlives it.
type session struct {
	Kind     string    `json:"k"`
	Email    string    `json:"e"`
	At       time.Time `json:"t"`
	Approved bool      `json:"a,omitempty"`
}

const (
	kindPending = "oidc-pending"
	kindSession = "oidc-session"
)

// Begin starts a sign-in that comes back to ret. The cookie it gives holds the state and the PKCE verifier sealed.
func (o *OIDC) Begin(ctx context.Context, ret string) (cookie, authorizeURL string, err error) {
	p, err := o.provider(ctx)
	if err != nil {
		return "", "", err
	}
	state, verifier := random(), oauth2.GenerateVerifier()
	cookie, err = sealCookie(o.box, pending{Kind: kindPending, State: state, Verifier: verifier, Return: ret, At: o.now()})
	if err != nil {
		return "", "", err
	}
	return cookie, p.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), nil
}

// Finish takes the provider's answer: the state must match the browser's cookie, sealed here in the last ten minutes.
// It gives the session cookie and the path the sign-in began for.
func (o *OIDC) Finish(ctx context.Context, cookie, state, code string) (string, string, error) {
	var pend pending
	if err := openCookie(o.box, cookie, kindPending, &pend); err != nil || state == "" ||
		subtle.ConstantTimeCompare([]byte(pend.State), []byte(state)) != 1 || o.now().Sub(pend.At) >= stateLife {
		return "", "", domain.ErrSignInState
	}
	if code == "" {
		return "", "", domain.ErrTokenRefused
	}
	p, err := o.provider(ctx)
	if err != nil {
		return "", "", err
	}
	t, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(pend.Verifier))
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) {
		return "", "", fmt.Errorf("%w: %s", domain.ErrTokenRefused, refused.ErrorCode)
	}
	if err != nil {
		return "", "", fmt.Errorf("exchange the code: %w", err)
	}
	email, name, err := p.person(ctx, t)
	if err != nil {
		return "", "", err
	}
	if err := o.names.SaveName(ctx, domain.Person(email), name); err != nil {
		return "", "", fmt.Errorf("save the name of %s: %w", email, err)
	}
	s, err := sealCookie(o.box, session{Kind: kindSession, Email: email, At: o.now()})
	return s, pend.Return, err
}

// ApprovedSessionFor is the session an approved sign-in hands a command, marked as one.
func (o *OIDC) ApprovedSessionFor(p domain.Person) (string, error) {
	return sealCookie(o.box, session{Kind: kindSession, Email: string(p), At: o.now(), Approved: true})
}

// personClaims are the claims that name the person, in the ID token or at the userinfo endpoint.
type personClaims struct {
	Email      string `json:"email"`
	Verified   *bool  `json:"email_verified"`
	Name       string `json:"name"`
	GivenName  string `json:"given_name"`
	FamilyName string `json:"family_name"`
}

// name is the name claim, or else the given and family names joined.
func (c personClaims) name() string {
	if n := strings.TrimSpace(c.Name); n != "" {
		return n
	}
	return strings.TrimSpace(strings.TrimSpace(c.GivenName) + " " + strings.TrimSpace(c.FamilyName))
}

// or fills what c lacks, the email or the name, from other.
func (c personClaims) or(other personClaims) personClaims {
	if c.Email == "" {
		c.Email, c.Verified = other.Email, other.Verified
	}
	if c.name() == "" {
		c.Name, c.GivenName, c.FamilyName = other.Name, other.GivenName, other.FamilyName
	}
	return c
}

// person is the verified email and the name of the ID token the provider gave with t. What the token lacks, as Authgear
// gives a public client no profile in it, the portal reads at the userinfo endpoint with t's access token. A userinfo
// endpoint that fails fails the sign-in only when the token has no email.
func (p *provider) person(ctx context.Context, t *oauth2.Token) (email, name string, err error) {
	raw, _ := t.Extra("id_token").(string)
	if raw == "" {
		return "", "", fmt.Errorf("%w: no ID token", domain.ErrTokenRefused)
	}
	id, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", domain.ErrTokenRefused, err)
	}
	var claims personClaims
	if err := id.Claims(&claims); err != nil {
		return "", "", fmt.Errorf("%w: %w", domain.ErrTokenRefused, err)
	}
	if claims.Email == "" || claims.name() == "" {
		info, err := p.userinfo(ctx, t, id.Subject)
		switch {
		case err == nil:
			claims = claims.or(info)
		case claims.Email == "":
			return "", "", err
		}
	}
	if claims.Email == "" || (claims.Verified != nil && !*claims.Verified) {
		return "", "", fmt.Errorf("%w: no verified email", domain.ErrTokenRefused)
	}
	return claims.Email, claims.name(), nil
}

// userinfo is what the userinfo endpoint says of the subject the ID token named.
func (p *provider) userinfo(ctx context.Context, t *oauth2.Token, subject string) (personClaims, error) {
	var claims personClaims
	info, err := p.info.UserInfo(ctx, oauth2.StaticTokenSource(t))
	if err != nil {
		return claims, fmt.Errorf("read the userinfo endpoint: %w", err)
	}
	if info.Subject != subject {
		return claims, fmt.Errorf("%w: userinfo names another subject", domain.ErrTokenRefused)
	}
	if err := info.Claims(&claims); err != nil {
		return claims, fmt.Errorf("%w: %w", domain.ErrTokenRefused, err)
	}
	return claims, nil
}

// Resolve gives the email a session cookie names and whether an approval handed it out, and domain.ErrSignedOut for
// one that is not sealed here or is past its life.
func (o *OIDC) Resolve(_ context.Context, cookie string) (email string, approved bool, err error) {
	var s session
	if err := openCookie(o.box, cookie, kindSession, &s); err != nil || s.Email == "" || o.now().Sub(s.At) >= oidcSessionLife {
		return "", false, domain.ErrSignedOut
	}
	return s.Email, s.Approved, nil
}

// SignOut gives where the browser goes once its cookie is gone: the portal's signed-out page. The provider's own
// session stays, so signing in again is one click. The provider's end of session is not used: Authgear ignores the
// post-logout redirect and ends at its own login page.
func (o *OIDC) SignOut(context.Context, string) (string, error) {
	return "/signed-out", nil
}
