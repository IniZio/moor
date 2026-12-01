package domain

import (
	"context"
	"errors"
	"time"
)

// ForgeAccount is a person as their forge knows them. Host and ID name them for good; Login and Name are for display
// and may change.
type ForgeAccount struct {
	Host, ID    string
	Login, Name string
}

// Key is the person key the portal records for the account, such as github.com/1234567.
func (a ForgeAccount) Key() Person { return Person(a.Host + "/" + a.ID) }

// UserTokens is a person's token pair from their forge, with how long each part lasts from its issue. A zero life never
// ends.
type UserTokens struct {
	Access, Refresh         string
	AccessLife, RefreshLife time.Duration
}

// Identity is a forge's user authorization: the web flow with state and a PKCE S256 challenge, the pair's refresh and
// revoke, who a token belongs to, and the repositories it reaches through the app. Name is the forge as people call it.
type Identity interface {
	AuthorizeURL(state, challenge string) string
	Exchange(ctx context.Context, code, verifier string) (UserTokens, error)
	Refresh(ctx context.Context, t UserTokens) (UserTokens, error)
	Revoke(ctx context.Context, t UserTokens) error
	Me(ctx context.Context, token string) (ForgeAccount, error)
	Repositories(ctx context.Context, token string) ([]RepoAccess, error)
	Name() string
}

// SealedTokens is a person's pair as stored: sealed, the id of the key that sealed it, and when its access token ends,
// which the portal reads without opening the seal. AccessEnds is zero for a token that does not end.
type SealedTokens struct {
	Sealed     []byte
	KeyID      string
	AccessEnds time.Time
}

// SignInSession is a stored session. ID is the hash of the cookie's value, never the value itself.
type SignInSession struct {
	ID         []byte
	Account    ForgeAccount
	Started    time.Time
	Used       time.Time
	AccessEnds time.Time
}

// PendingSignIn is a sign-in sent to the forge and not yet back, kept by the hash of its state.
type PendingSignIn struct {
	State    []byte
	Verifier string
	Return   string
	At       time.Time
}

var (
	// ErrTokenRefused is the forge refusing a code or a refresh token, as opposed to not answering.
	ErrTokenRefused = errors.New("the forge refused the token")
	// ErrSignedOut is a request with no live session.
	ErrSignedOut = errors.New("not signed in")
	// ErrSignInState is a callback whose state is missing, wrong, used or too old.
	ErrSignInState = errors.New("the sign-in state does not match")
	// ErrNoRepository is a person whose token reaches no repository through the app.
	ErrNoRepository = errors.New("no repository through the app")
)
