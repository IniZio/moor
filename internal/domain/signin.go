package domain

import (
	"context"
	"errors"
	"strings"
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
	// DeviceStart and DevicePoll are the device flow for a command line; DevicePoll answers ErrDevicePending until the
	// person approves.
	DeviceStart(ctx context.Context) (Device, error)
	DevicePoll(ctx context.Context, d Device) (UserTokens, error)
	Me(ctx context.Context, token string) (ForgeAccount, error)
	Repositories(ctx context.Context, token string) ([]RepoAccess, error)
	// CommitFile and OpenPullRequest write with the person's own token, so the forge records the change as theirs.
	CommitFile(ctx context.Context, token string, c FileCommit) (FileCommitted, error)
	OpenPullRequest(ctx context.Context, token string, p NewPullRequest) (string, error)
	Name() string
}

// FileCommit is one file written to a branch: its whole new text, and the blob it replaces, empty for a new file. From
// names the branch a missing Branch starts at; with From empty, Branch must exist.
type FileCommit struct {
	Repo                Repo
	Branch, From        string
	Path, Text, Message string
	BaseBlob            string
}

// FileCommitted is a FileCommit made: the new commit and the file's new blob, the next save's BaseBlob.
type FileCommitted struct {
	Commit Commit
	Blob   string
}

// NewPullRequest asks to merge the branch Head into Base of Repo.
type NewPullRequest struct {
	Repo                    Repo
	Head, Base, Title, Body string
}

// Device is a device flow under way: the code the portal polls with, the code the person types at VerifyURL, and how
// often to poll and for how long. VerifyComplete, when set, is VerifyURL with the code in it.
type Device struct {
	Code, UserCode, VerifyURL, VerifyComplete string
	Interval, ExpiresIn                       time.Duration
}

// ServiceToken is a service token as listed: its name, who made it and when. Its value is never kept.
type ServiceToken struct {
	Name      string
	CreatedBy Person
	CreatedAt time.Time
}

// ServiceTokenPrefix starts every service token's value, so the portal tells one from a session at a glance.
const ServiceTokenPrefix = "moor_svc_"

// ServiceName checks a service token's name: lowercase letters, digits and hyphens, 1 to 40, starting with a letter or
// digit.
func ServiceName(name string) error {
	if name == "" || len(name) > 40 || name[0] == '-' || strings.ContainsFunc(name, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-'
	}) {
		return ErrBadServiceName
	}
	return nil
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
	ErrTokenRefused = errors.New("GitHub refused the token")
	// ErrSignedOut is a request with no live session.
	ErrSignedOut = errors.New("not signed in")
	// ErrSignInState is a callback whose state is missing, wrong, used or too old.
	ErrSignInState = errors.New("the sign-in state does not match")
	// ErrNoRepository is a person whose token reaches no repository through the app.
	ErrNoRepository = errors.New("no repository through the app")
	// ErrDevicePending is a device flow the person has not approved yet.
	ErrDevicePending = errors.New("the device sign-in is not approved yet")
	// ErrConflict is a write over a file that changed since it was read.
	ErrConflict = errors.New("the file changed since it was read")
	// ErrPushRefused is the forge refusing the person's write: no push, or a branch that takes changes only by pull request.
	ErrPushRefused = errors.New("GitHub refused the write")
	// ErrBadServiceName is a service token name ServiceName refuses.
	ErrBadServiceName = errors.New("a service token name is 1 to 40 lowercase letters, digits and hyphens")
)
