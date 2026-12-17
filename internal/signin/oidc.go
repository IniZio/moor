package signin

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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
// PKCE alone protects. RedirectURL is the portal's /signin/callback.
type OIDCConfig struct {
	Issuer, ClientID, ClientSecret, RedirectURL string
}

// OIDC signs people in through an OpenID provider with the authorization code and PKCE. It stores nothing: the
// pending sign-in and the session are sealed cookies, and the person is the email the provider vouches for. It reads
// the provider's discovery document at the first sign-in, so the portal starts while the provider is away.
type OIDC struct {
	cfg OIDCConfig
	box Sealer
	now func() time.Time

	mu sync.Mutex
	p  *provider
}

// provider is what the discovery document gave.
type provider struct {
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	info     *oidc.Provider
	endURL   string
}

func NewOIDC(cfg OIDCConfig, box Sealer, now func() time.Time) *OIDC {
	return &OIDC{cfg: cfg, box: box, now: now}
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
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := p.Claims(&extra); err != nil {
		return nil, fmt.Errorf("read the OIDC provider %s: %w", o.cfg.Issuer, err)
	}
	end := ""
	if extra.EndSession != "" {
		end = extra.EndSession + "?" + url.Values{"client_id": {o.cfg.ClientID}}.Encode()
	}
	o.p = &provider{
		oauth: oauth2.Config{
			ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, RedirectURL: o.cfg.RedirectURL,
			Endpoint: p.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "email"},
		},
		verifier: p.VerifierContext(ctx, &oidc.Config{ClientID: o.cfg.ClientID, Now: o.now}),
		info:     p,
		endURL:   end,
	}
	return o.p, nil
}

// pending is a sign-in sent to the provider, sealed in the browser's state cookie.
type pending struct {
	Kind     string    `json:"k"`
	State    string    `json:"s"`
	Verifier string    `json:"v"`
	Return   string    `json:"r"`
	At       time.Time `json:"t"`
}

// session is a person signed in, sealed in the browser's session cookie.
type session struct {
	Kind  string    `json:"k"`
	Email string    `json:"e"`
	At    time.Time `json:"t"`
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
	cookie, err = o.seal(pending{Kind: kindPending, State: state, Verifier: verifier, Return: ret, At: o.now()})
	if err != nil {
		return "", "", err
	}
	return cookie, p.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), nil
}

// Finish takes the provider's answer: the state must match the browser's cookie, sealed here in the last ten minutes.
// It gives the session cookie and the path the sign-in began for.
func (o *OIDC) Finish(ctx context.Context, cookie, state, code string) (string, string, error) {
	var pend pending
	if err := o.open(cookie, kindPending, &pend); err != nil || state == "" ||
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
	email, err := p.email(ctx, t)
	if err != nil {
		return "", "", err
	}
	s, err := o.seal(session{Kind: kindSession, Email: email, At: o.now()})
	return s, pend.Return, err
}

// emailClaims are the claims that name the person, in the ID token or at the userinfo endpoint.
type emailClaims struct {
	Email    string `json:"email"`
	Verified *bool  `json:"email_verified"`
}

// email is the verified email of the ID token the provider gave with t. An ID token without one, as Authgear gives a
// public client, sends the portal to the userinfo endpoint with t's access token for it.
func (p *provider) email(ctx context.Context, t *oauth2.Token) (string, error) {
	raw, _ := t.Extra("id_token").(string)
	if raw == "" {
		return "", fmt.Errorf("%w: no ID token", domain.ErrTokenRefused)
	}
	id, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrTokenRefused, err)
	}
	var claims emailClaims
	if err := id.Claims(&claims); err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrTokenRefused, err)
	}
	if claims.Email == "" {
		if claims, err = p.userinfo(ctx, t, id.Subject); err != nil {
			return "", err
		}
	}
	if claims.Email == "" || (claims.Verified != nil && !*claims.Verified) {
		return "", fmt.Errorf("%w: no verified email", domain.ErrTokenRefused)
	}
	return claims.Email, nil
}

// userinfo is what the userinfo endpoint says of the subject the ID token named.
func (p *provider) userinfo(ctx context.Context, t *oauth2.Token, subject string) (emailClaims, error) {
	var claims emailClaims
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

// Resolve gives the email a session cookie names, and domain.ErrSignedOut for one that is not sealed here or is past
// its life.
func (o *OIDC) Resolve(_ context.Context, cookie string) (string, error) {
	var s session
	if err := o.open(cookie, kindSession, &s); err != nil || s.Email == "" || o.now().Sub(s.At) >= oidcSessionLife {
		return "", domain.ErrSignedOut
	}
	return s.Email, nil
}

// SignOut gives where the browser goes once its cookie is gone: the provider's end of session when it has one, so
// the next visit asks the person again, and the portal's root without one.
func (o *OIDC) SignOut(ctx context.Context, _ string) (string, error) {
	p, err := o.provider(ctx)
	if err != nil || p.endURL == "" {
		return "/", nil //nolint:nilerr // the cookie is gone either way, and the root sends the browser to sign in
	}
	return p.endURL, nil
}

// seal is v sealed for a cookie: the key id, a dot, and the sealed JSON.
func (o *OIDC) seal(v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("seal a sign-in cookie: %w", err)
	}
	sealed, keyID, err := o.box.Seal(plain)
	if err != nil {
		return "", fmt.Errorf("seal a sign-in cookie: %w", err)
	}
	return keyID + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// open reads into v a cookie seal made for kind.
func (o *OIDC) open(cookie, kind string, v any) error {
	keyID, enc, ok := strings.Cut(cookie, ".")
	if !ok {
		return errors.New("not a sealed cookie")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return fmt.Errorf("decode the cookie: %w", err)
	}
	plain, err := o.box.Open(sealed, keyID)
	if err != nil {
		return fmt.Errorf("open the cookie: %w", err)
	}
	var k struct {
		Kind string `json:"k"`
	}
	if err := json.Unmarshal(plain, &k); err != nil || k.Kind != kind {
		return errors.New("a cookie of another kind")
	}
	return json.Unmarshal(plain, v) //nolint:wrapcheck // the caller refuses any error alike
}
