package signin

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Linker keeps which person an account on a surface belongs to.
type Linker interface {
	Link(ctx context.Context, a domain.Account, p domain.Person, at time.Time) error
	AccountsOf(ctx context.Context, p domain.Person) ([]domain.Account, error)
	PersonOf(ctx context.Context, a domain.Account) (domain.Person, bool, error)
	// Unlink drops the account's link when it is the person's, and gives domain.ErrNotFound when it is not.
	Unlink(ctx context.Context, p domain.Person, a domain.Account) error
}

// Connect links a person's GitHub account to their moor person. It sends the person through the App's user
// authorization and links the account GitHub's own answer names, never one a person or an email claims. The user's
// token proves the account once and is revoked, so moor holds none. It stores nothing for the flow in between: the
// state and the PKCE verifier are sealed in the browser's cookie, as the OpenID sign-in keeps its own.
type Connect struct {
	id    domain.Identity
	links Linker
	box   Sealer
	now   func() time.Time
}

// NewConnect is a Connect through id, which should carry its own callback, linking in links.
func NewConnect(id domain.Identity, links Linker, box Sealer, now func() time.Time) *Connect {
	return &Connect{id: id, links: links, box: box, now: now}
}

// connecting is a connect sent to GitHub, sealed in the browser's cookie. Person is who began it, so the cookie
// finishes it for nobody else.
type connecting struct {
	Kind     string        `json:"k"`
	State    string        `json:"s"`
	Verifier string        `json:"v"`
	Return   string        `json:"r"`
	Person   domain.Person `json:"p"`
	At       time.Time     `json:"t"`
}

const (
	kindConnect = "connect-pending"
	revokeLife  = 10 * time.Second
)

// Begin starts a connect for who that comes back to ret, a path on the portal. It gives the cookie to keep in the
// browser and the address to send it to.
func (c *Connect) Begin(_ context.Context, who domain.Person, ret string) (cookie, authorizeURL string, err error) {
	state, verifier := random(), random()
	cookie, err = sealCookie(c.box, connecting{Kind: kindConnect, State: state, Verifier: verifier, Return: ret, Person: who, At: c.now()})
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	return cookie, c.id.AuthorizeURL(state, base64.RawURLEncoding.EncodeToString(sum[:])), nil
}

// Finish takes GitHub's answer. The state must be the one sealed in the browser's cookie for who in the last ten
// minutes. It exchanges the code, reads which GitHub account the token belongs to, revokes the token and links the
// account to who. It gives the account and the path the connect began for.
func (c *Connect) Finish(ctx context.Context, who domain.Person, cookie, state, code string) (domain.Account, string, error) {
	var pend connecting
	if err := openCookie(c.box, cookie, kindConnect, &pend); err != nil || state == "" ||
		subtle.ConstantTimeCompare([]byte(pend.State), []byte(state)) != 1 || pend.Person != who || c.now().Sub(pend.At) >= stateLife {
		return domain.Account{}, "", domain.ErrSignInState
	}
	if code == "" {
		return domain.Account{}, "", domain.ErrTokenRefused
	}
	t, err := c.id.Exchange(ctx, code, pend.Verifier)
	if err != nil {
		return domain.Account{}, "", fmt.Errorf("exchange the code: %w", err)
	}
	defer c.revoke(context.WithoutCancel(ctx), t)
	me, err := c.id.Me(ctx, t.Access)
	if err != nil {
		return domain.Account{}, "", fmt.Errorf("read who connected: %w", err)
	}
	a := domain.GitHubAccount(me)
	if a.ID == "" {
		return domain.Account{}, "", fmt.Errorf("read who connected: %w", domain.ErrTokenRefused)
	}
	if err := c.links.Link(ctx, a, who, c.now()); err != nil {
		return domain.Account{}, "", fmt.Errorf("link %s: %w", a.Login, err)
	}
	return a, pend.Return, nil
}

// revoke deletes the token at GitHub, which revokes that one token and leaves the person's authorization of the App.
// It runs on a context that outlives the request, so a browser that leaves mid-connect still leaves moor holding nothing.
func (c *Connect) revoke(ctx context.Context, t domain.UserTokens) {
	ctx, cancel := context.WithTimeout(ctx, revokeLife)
	defer cancel()
	if err := c.id.Revoke(ctx, t); err != nil {
		slog.Warn("connect: revoke the token", "err", err)
	}
}

// Linked are the GitHub accounts linked to who, the newest first.
func (c *Connect) Linked(ctx context.Context, who domain.Person) ([]domain.Account, error) {
	all, err := c.links.AccountsOf(ctx, who)
	if err != nil {
		return nil, fmt.Errorf("read the accounts of %s: %w", who, err)
	}
	var out []domain.Account
	for _, a := range all {
		if a.Surface == domain.SurfaceGitHub {
			out = append(out, a)
		}
	}
	return out, nil
}

// PersonOf is the person an account is linked to, and false when nobody linked it.
func (c *Connect) PersonOf(ctx context.Context, a domain.Account) (domain.Person, bool, error) {
	p, ok, err := c.links.PersonOf(ctx, a)
	if err != nil {
		return "", false, fmt.Errorf("read who %s account %s is: %w", a.Surface, a.ID, err)
	}
	return p, ok, nil
}

// Disconnect drops the link of the GitHub account with id from who, and gives domain.ErrNotFound when it is not theirs.
func (c *Connect) Disconnect(ctx context.Context, who domain.Person, id string) error {
	if err := c.links.Unlink(ctx, who, domain.Account{Surface: domain.SurfaceGitHub, ID: id}); err != nil {
		return fmt.Errorf("drop GitHub account %s of %s: %w", id, who, err)
	}
	return nil
}
