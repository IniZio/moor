package signin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/IniZio/moor/internal/domain"
)

// bearerLife is how long a checked access token is taken without asking the provider again, so a revoked one stops
// working within it.
const bearerLife = 5 * time.Minute

const (
	userinfoTimeout = 10 * time.Second
	maxUserinfo     = 1 << 20
)

// BearerScopes are what an access token needs: openid opens the userinfo endpoint, email names the person there, and
// offline_access lets the client refresh the token with no second sign-in.
func BearerScopes() []string {
	return []string{oidc.ScopeOpenID, "email", oidc.ScopeOfflineAccess}
}

// bearers are the access tokens checked lately, by hash.
type bearers struct {
	mu    sync.Mutex
	known map[[sha256.Size]byte]bearer
}

type bearer struct {
	email string
	until time.Time
}

func (b *bearers) get(key [sha256.Size]byte, now time.Time) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	k, ok := b.known[key]
	return k.email, ok && now.Before(k.until)
}

// put keeps k and drops every token past its time.
func (b *bearers) put(key [sha256.Size]byte, k bearer, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.known == nil {
		b.known = map[[sha256.Size]byte]bearer{}
	}
	for old, v := range b.known {
		if !now.Before(v.until) {
			delete(b.known, old)
		}
	}
	b.known[key] = k
}

// ResolveBearer gives the verified email of the person an access token was issued for. The provider must have signed
// the token for cfg.Resource, so one meant for another service is refused. The token names no email, so the userinfo
// endpoint does. A token that is not valid is domain.ErrSignedOut.
func (o *OIDC) ResolveBearer(ctx context.Context, token string) (string, error) {
	if o.cfg.Resource == "" {
		return "", domain.ErrSignedOut
	}
	key, now := sha256.Sum256([]byte(token)), o.now()
	if email, ok := o.bearers.get(key, now); ok {
		return email, nil
	}
	p, err := o.provider(ctx)
	if err != nil {
		return "", err
	}
	t, err := p.access.Verify(ctx, token)
	if err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrSignedOut, err)
	}
	email, err := p.bearerEmail(ctx, token, t.Subject)
	if err != nil {
		return "", err
	}
	until := now.Add(bearerLife)
	if t.Expiry.Before(until) {
		until = t.Expiry
	}
	o.bearers.put(key, bearer{email: email, until: until}, now)
	return email, nil
}

// bearerEmail asks the userinfo endpoint who token is for. The provider answers 401 or 403 for a token it revoked or
// gave no openid scope.
func (p *provider) bearerEmail(ctx context.Context, token, subject string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, userinfoTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.info.UserInfoEndpoint(), http.NoBody)
	if err != nil {
		return "", fmt.Errorf("ask the userinfo endpoint: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("ask the userinfo endpoint: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", fmt.Errorf("%w: the provider refused the token", domain.ErrSignedOut)
	default:
		return "", fmt.Errorf("the userinfo endpoint answered %d", resp.StatusCode)
	}
	var who struct {
		personClaims
		Subject string `json:"sub"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxUserinfo)).Decode(&who); err != nil {
		return "", fmt.Errorf("read the userinfo answer: %w", err)
	}
	switch {
	case who.Subject != subject:
		return "", fmt.Errorf("%w: userinfo names another subject", domain.ErrSignedOut)
	case who.Email == "" || (who.Verified != nil && !*who.Verified):
		return "", fmt.Errorf("%w: no verified email; sign in with the email scope", domain.ErrSignedOut)
	}
	return who.Email, nil
}
