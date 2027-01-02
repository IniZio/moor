// Package signin keeps people signed in to the portal through their forge's user authorization: the web flow's state
// and PKCE, sessions with idle and absolute ends, and the person's token pair, refreshed before it ends.
package signin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	idleLimit    = 7 * 24 * time.Hour
	ageLimit     = 30 * 24 * time.Hour
	refreshAhead = 5 * time.Minute
	stateLife    = 10 * time.Minute
	touchEvery   = time.Minute
	signOutLife  = 10 * time.Second
)

// Store keeps pending sign-ins, people with their sealed pair, and sessions.
type Store interface {
	// SavePending keeps p and drops pending sign-ins started before stale.
	SavePending(ctx context.Context, p domain.PendingSignIn, stale time.Time) error
	// StaleSignIns drops pending sign-ins started before stale and lists sessions used before idle or started before aged.
	StaleSignIns(ctx context.Context, stale, idle, aged time.Time) ([][]byte, error)
	// TakePending removes and returns the pending sign-in of state, and domain.ErrNotFound when none started since.
	TakePending(ctx context.Context, state []byte, since time.Time) (domain.PendingSignIn, error)
	// SignIn saves the person with their new pair and adds the session.
	SignIn(ctx context.Context, a domain.ForgeAccount, t domain.SealedTokens, s domain.SignInSession) error
	// Session reads a session, and domain.ErrNotFound for none.
	Session(ctx context.Context, id []byte) (domain.SignInSession, error)
	Touch(ctx context.Context, id []byte, at time.Time) error
	// EndSession removes a session. When it was the person's last it also drops their pair and returns it with true.
	EndSession(ctx context.Context, id []byte) (domain.SealedTokens, bool, error)
	// EndAll removes every session of the person and drops their pair.
	EndAll(ctx context.Context, a domain.ForgeAccount) error
	// RefreshTokens runs fn on the person's pair with the person locked, and stores what fn returns.
	RefreshTokens(ctx context.Context, a domain.ForgeAccount, fn func(domain.SealedTokens) (domain.SealedTokens, error)) error
	// Reach reads the person's repositories as last read, and a zero Reach before any read.
	Reach(ctx context.Context, a domain.ForgeAccount) (domain.Reach, error)
	// RefreshReach runs fn on the person's set and pair with the person locked, and stores the set fn returns.
	RefreshReach(ctx context.Context, a domain.ForgeAccount, fn func(domain.Reach, domain.SealedTokens) (domain.Reach, error)) (domain.Reach, error)
	// OutdateReaches has every person's set read again on their next request.
	OutdateReaches(ctx context.Context) error
}

// Sealer seals and opens the stored pair, as the settings' secret values are sealed.
type Sealer interface {
	Seal(plain []byte) ([]byte, string, error)
	Open(sealed []byte, keyID string) ([]byte, error)
}

// Service is the portal's own sign-in.
type Service struct {
	id    domain.Identity
	store Store
	box   Sealer
	now   func() time.Time
}

func New(id domain.Identity, store Store, box Sealer, now func() time.Time) *Service {
	return &Service{id: id, store: store, box: box, now: now}
}

// Begin starts a sign-in that comes back to ret, a path on the portal. It gives the state the browser keeps in a cookie
// and the forge's address to send it to.
func (s *Service) Begin(ctx context.Context, ret string) (state, authorizeURL string, err error) {
	state, verifier := random(), random()
	now := s.now()
	p := domain.PendingSignIn{State: hash(state), Verifier: verifier, Return: ret, At: now}
	if err := s.store.SavePending(ctx, p, now.Add(-stateLife)); err != nil {
		return "", "", fmt.Errorf("start a sign-in: %w", err)
	}
	sum := sha256.Sum256([]byte(verifier))
	return state, s.id.AuthorizeURL(state, base64.RawURLEncoding.EncodeToString(sum[:])), nil
}

// Finish takes the forge's answer. The state must be the one in the browser's cookie and a pending one, which it uses
// up. It gives a new session id and the path the sign-in began for.
func (s *Service) Finish(ctx context.Context, cookieState, state, code string) (session, ret string, err error) {
	if cookieState == "" || subtle.ConstantTimeCompare([]byte(cookieState), []byte(state)) != 1 {
		return "", "", domain.ErrSignInState
	}
	p, err := s.store.TakePending(ctx, hash(state), s.now().Add(-stateLife))
	if errors.Is(err, domain.ErrNotFound) {
		return "", "", domain.ErrSignInState
	}
	if err != nil {
		return "", "", fmt.Errorf("finish a sign-in: %w", err)
	}
	if code == "" {
		return "", "", domain.ErrTokenRefused
	}
	t, err := s.id.Exchange(ctx, code, p.Verifier)
	if err != nil {
		return "", "", fmt.Errorf("exchange the code: %w", err)
	}
	session, _, err = s.open(ctx, t)
	return session, p.Return, err
}

// DeviceStart starts the forge's device flow for a command line.
func (s *Service) DeviceStart(ctx context.Context) (domain.Device, error) {
	d, err := s.id.DeviceStart(ctx)
	if err != nil {
		return d, fmt.Errorf("start a device sign-in: %w", err)
	}
	return d, nil
}

// DeviceFinish polls the device flow of code once. Approved, it signs the person in as Finish does and gives the
// session id, which the command line sends as its bearer token, and their account.
func (s *Service) DeviceFinish(ctx context.Context, code string) (string, domain.ForgeAccount, error) {
	t, err := s.id.DevicePoll(ctx, domain.Device{Code: code})
	if err != nil {
		return "", domain.ForgeAccount{}, fmt.Errorf("poll the device sign-in: %w", err)
	}
	return s.open(ctx, t)
}

// open admits the person the pair belongs to, keeps it sealed and starts a new session.
func (s *Service) open(ctx context.Context, t domain.UserTokens) (string, domain.ForgeAccount, error) {
	a, repos, err := s.admit(ctx, t)
	if err != nil {
		return "", a, err
	}
	sealed, err := s.seal(t)
	if err != nil {
		return "", a, err
	}
	session, now := random(), s.now()
	if err := s.store.SignIn(ctx, a, sealed, domain.SignInSession{ID: hash(session), Account: a, Started: now, Used: now}); err != nil {
		return "", a, fmt.Errorf("save the sign-in: %w", err)
	}
	if _, err := s.store.RefreshReach(ctx, a, func(domain.Reach, domain.SealedTokens) (domain.Reach, error) {
		return domain.Reach{Repos: repos, FetchedAt: now}, nil
	}); err != nil {
		return "", a, fmt.Errorf("save the repositories of %s: %w", a.Login, err)
	}
	return session, a, nil
}

// admit reads who the token belongs to and their repositories, and refuses, revoking the token, a person it gives no
// repository through the app.
func (s *Service) admit(ctx context.Context, t domain.UserTokens) (domain.ForgeAccount, []domain.RepoAccess, error) {
	a, err := s.id.Me(ctx, t.Access)
	if err != nil {
		return a, nil, fmt.Errorf("read who signed in: %w", err)
	}
	repos, err := s.id.Repositories(ctx, t.Access)
	if err != nil {
		return a, nil, fmt.Errorf("read the repositories of %s: %w", a.Login, err)
	}
	if len(repos) == 0 {
		s.revoke(ctx, t)
		return a, nil, domain.ErrNoRepository
	}
	return a, repos, nil
}

// Sight is the person's set, read again when due; a silent forge keeps it, an empty one ends their sessions.
func (s *Service) Sight(ctx context.Context, a domain.ForgeAccount) (domain.Sight, error) {
	cur, err := s.store.Reach(ctx, a)
	if err != nil {
		return domain.Sight{}, fmt.Errorf("read the repositories of %s: %w", a.Login, err)
	}
	if cur.Due(s.now()) {
		if cur, err = s.readReach(ctx, a); err != nil {
			return domain.Sight{}, err
		}
	}
	return domain.SightOf(cur, s.id.Name(), s.now()), nil
}

// StoredSight is what person p sees as their repositories were last read, without asking the forge: every repository
// for a person who is no forge account, and none for an account never read.
func (s *Service) StoredSight(ctx context.Context, p domain.Person) (domain.Sight, error) {
	if p.Kind() != domain.PersonForge {
		return domain.Sight{}, nil
	}
	host, id, _ := strings.Cut(string(p), "/")
	cur, err := s.store.Reach(ctx, domain.ForgeAccount{Host: host, ID: id})
	if err != nil {
		return domain.Sight{}, fmt.Errorf("read the repositories of %s: %w", p, err)
	}
	return domain.SightOf(cur, s.id.Name(), s.now()), nil
}

func (s *Service) readReach(ctx context.Context, a domain.ForgeAccount) (domain.Reach, error) {
	got, err := s.store.RefreshReach(ctx, a, func(cur domain.Reach, pair domain.SealedTokens) (domain.Reach, error) {
		return s.reread(ctx, a, cur, pair)
	})
	if err != nil {
		return got, fmt.Errorf("read the repositories of %s: %w", a.Login, err)
	}
	if len(got.Repos) == 0 && !got.FetchedAt.IsZero() && !got.FailedAt.After(got.FetchedAt) {
		if err := s.store.EndAll(ctx, a); err != nil {
			return got, fmt.Errorf("end the sessions of %s: %w", a.Login, err)
		}
		return got, domain.ErrSignedOut
	}
	return got, nil
}

func (s *Service) reread(ctx context.Context, a domain.ForgeAccount, cur domain.Reach, pair domain.SealedTokens) (domain.Reach, error) {
	now := s.now()
	if !cur.Due(now) || len(pair.Sealed) == 0 {
		return cur, nil
	}
	t, err := s.unseal(pair)
	if err != nil {
		return cur, err
	}
	repos, err := s.id.Repositories(ctx, t.Access)
	if err != nil {
		slog.Warn("sign-in: read the repositories, the last set stays", "person", a.Login, "err", err)
		cur.FailedAt, cur.Outdated = now, false
		return cur, nil
	}
	return domain.Reach{Repos: repos, FetchedAt: now}, nil
}

// InstallsChanged has every person's set read again on their next request, as the app's installations changed.
func (s *Service) InstallsChanged(ctx context.Context) error {
	if err := s.store.OutdateReaches(ctx); err != nil {
		return fmt.Errorf("outdate the repositories of people: %w", err)
	}
	return nil
}

// Resolve gives the person a session belongs to, ending a session past its idle or absolute end and refreshing their
// token near its end. It answers domain.ErrSignedOut for no live session.
func (s *Service) Resolve(ctx context.Context, session string) (domain.ForgeAccount, error) {
	id, now := hash(session), s.now()
	ss, err := s.store.Session(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.ForgeAccount{}, domain.ErrSignedOut
	}
	if err != nil {
		return domain.ForgeAccount{}, fmt.Errorf("read the session: %w", err)
	}
	if expired(ss, now) {
		if err := s.end(ctx, id); err != nil {
			return domain.ForgeAccount{}, err
		}
		return domain.ForgeAccount{}, domain.ErrSignedOut
	}
	if due(ss.AccessEnds, now) {
		if err := s.refresh(ctx, ss.Account); err != nil {
			return domain.ForgeAccount{}, err
		}
	}
	return ss.Account, s.touch(ctx, ss, now)
}

func expired(ss domain.SignInSession, now time.Time) bool {
	return now.Sub(ss.Used) >= idleLimit || now.Sub(ss.Started) >= ageLimit
}

// touch records the session's use, at most once a minute.
func (s *Service) touch(ctx context.Context, ss domain.SignInSession, now time.Time) error {
	if now.Sub(ss.Used) < touchEvery {
		return nil
	}
	if err := s.store.Touch(ctx, ss.ID, now); err != nil {
		return fmt.Errorf("touch the session: %w", err)
	}
	return nil
}

// Sweep ends every session past its idle or absolute end, revoking a person's pair with their last, and drops
// sign-ins never finished. Running it again changes nothing.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.now()
	ids, err := s.store.StaleSignIns(ctx, now.Add(-stateLife), now.Add(-idleLimit), now.Add(-ageLimit))
	if err != nil {
		return fmt.Errorf("sweep sign-ins: %w", err)
	}
	for _, id := range ids {
		if err := s.end(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// SignOut ends the session, also when the browser's connection drops before it is done. The person's last session
// takes their pair with it.
func (s *Service) SignOut(ctx context.Context, session string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signOutLife)
	defer cancel()
	return s.end(ctx, hash(session))
}

func (s *Service) end(ctx context.Context, id []byte) error {
	pair, last, err := s.store.EndSession(ctx, id)
	if err != nil {
		return fmt.Errorf("end the session: %w", err)
	}
	if !last || len(pair.Sealed) == 0 {
		return nil
	}
	t, err := s.unseal(pair)
	if err != nil {
		return err
	}
	s.revoke(ctx, t)
	return nil
}

// TokenFor gives the person's own forge token, refreshed first near its end, for a write the forge records as theirs.
// No pair, or a refused refresh, is domain.ErrSignedOut; a forge that does not answer is an error.
func (s *Service) TokenFor(ctx context.Context, a domain.ForgeAccount) (string, error) {
	t, err := s.fresh(ctx, a)
	switch {
	case errors.Is(err, domain.ErrTokenRefused):
		return "", s.signOutAll(ctx, a)
	case err != nil:
		return "", err
	case t.Access == "":
		return "", domain.ErrSignedOut
	}
	return t.Access, nil
}

// refresh renews the person's pair when due. A refused refresh ends all their sessions. A forge that does not answer
// leaves the session as it is.
func (s *Service) refresh(ctx context.Context, a domain.ForgeAccount) error {
	_, err := s.fresh(ctx, a)
	switch {
	case errors.Is(err, domain.ErrTokenRefused):
		return s.signOutAll(ctx, a)
	case err != nil:
		slog.Warn("sign-in: token refresh failed, the session stays", "person", a.Login, "err", err)
	}
	return nil
}

// fresh gives the person's pair, renewed under their lock when due, so of requests that race only one refreshes. A
// person with no pair gets a zero pair.
func (s *Service) fresh(ctx context.Context, a domain.ForgeAccount) (domain.UserTokens, error) {
	var out domain.UserTokens
	err := s.store.RefreshTokens(ctx, a, func(cur domain.SealedTokens) (domain.SealedTokens, error) {
		t, err := s.unseal(cur)
		if err != nil {
			return cur, err
		}
		if !due(cur.AccessEnds, s.now()) {
			out = t
			return cur, nil
		}
		if t, err = s.id.Refresh(ctx, t); err != nil {
			return cur, fmt.Errorf("refresh the token of %s: %w", a.Login, err)
		}
		out = t
		return s.seal(t)
	})
	if err != nil {
		return out, fmt.Errorf("the tokens of %s: %w", a.Login, err)
	}
	return out, nil
}

func (s *Service) signOutAll(ctx context.Context, a domain.ForgeAccount) error {
	if err := s.store.EndAll(ctx, a); err != nil {
		return fmt.Errorf("end the sessions of %s: %w", a.Login, err)
	}
	return domain.ErrSignedOut
}

func (s *Service) revoke(ctx context.Context, t domain.UserTokens) {
	if err := s.id.Revoke(ctx, t); err != nil {
		slog.Warn("sign-in: revoke the token", "err", err)
	}
}

// pair is the stored form of a person's tokens, with when the forge issued them.
type pair struct {
	Tokens domain.UserTokens
	Issued time.Time
}

func (s *Service) seal(t domain.UserTokens) (domain.SealedTokens, error) {
	p := pair{Tokens: t, Issued: s.now()}
	plain, err := json.Marshal(p)
	if err != nil {
		return domain.SealedTokens{}, fmt.Errorf("seal the tokens: %w", err)
	}
	sealed, keyID, err := s.box.Seal(plain)
	if err != nil {
		return domain.SealedTokens{}, fmt.Errorf("seal the tokens: %w", err)
	}
	out := domain.SealedTokens{Sealed: sealed, KeyID: keyID}
	if t.AccessLife > 0 {
		out.AccessEnds = p.Issued.Add(t.AccessLife)
	}
	return out, nil
}

func (s *Service) unseal(st domain.SealedTokens) (domain.UserTokens, error) {
	plain, err := s.box.Open(st.Sealed, st.KeyID)
	if err != nil {
		return domain.UserTokens{}, fmt.Errorf("open the tokens: %w", err)
	}
	var p pair
	if err := json.Unmarshal(plain, &p); err != nil {
		return domain.UserTokens{}, fmt.Errorf("open the tokens: %w", err)
	}
	return p.Tokens, nil
}

func due(ends, now time.Time) bool { return !ends.IsZero() && !now.Before(ends.Add(-refreshAhead)) }

// random is 32 random bytes as URL-safe text, for a state, a verifier or a session id.
func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hash(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
