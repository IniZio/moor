package signin_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/signin"
)

// forge is a forge's user authorization in memory: the live tokens and whom they belong to. Methods these tests never
// reach are left to the embedded nil Identity.
type forge struct {
	domain.Identity
	n               int
	access, refresh map[string]string
	refreshes       int
}

func (f *forge) issue(login string) domain.UserTokens {
	f.n++
	t := domain.UserTokens{Access: fmt.Sprintf("access-%d", f.n), Refresh: fmt.Sprintf("refresh-%d", f.n), AccessLife: 10 * time.Minute}
	f.access[t.Access], f.refresh[t.Refresh] = login, login
	return t
}

// DevicePoll approves at once, the device code naming who signs in.
func (f *forge) DevicePoll(_ context.Context, d domain.Device) (domain.UserTokens, error) {
	return f.issue(d.Code), nil
}

func (f *forge) Refresh(_ context.Context, t domain.UserTokens) (domain.UserTokens, error) {
	login, ok := f.refresh[t.Refresh]
	if !ok {
		return domain.UserTokens{}, domain.ErrTokenRefused
	}
	delete(f.refresh, t.Refresh)
	delete(f.access, t.Access)
	f.refreshes++
	return f.issue(login), nil
}

func (f *forge) Me(_ context.Context, token string) (domain.ForgeAccount, error) {
	login, ok := f.access[token]
	if !ok {
		return domain.ForgeAccount{}, errors.New("bad credentials")
	}
	return domain.ForgeAccount{Host: "github.com", ID: login, Login: login}, nil
}

func (f *forge) Repositories(context.Context, string) ([]domain.RepoAccess, error) {
	return []domain.RepoAccess{{Repo: domain.Repo{Host: "github.com", Path: "example-org/team-home"}, Push: true}}, nil
}

func (f *forge) Revoke(ctx context.Context, t domain.UserTokens) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("revoke: %w", err)
	}
	delete(f.access, t.Access)
	return nil
}

// deauthorize drops every token of login, as a person revoking the app does.
func (f *forge) deauthorize(login string) {
	for _, m := range []map[string]string{f.access, f.refresh} {
		for t, who := range m {
			if who == login {
				delete(m, t)
			}
		}
	}
}

// memStore keeps people's pairs in memory; the methods these tests never reach are left to the embedded nil Store.
type memStore struct {
	signin.Store
	pairs   map[domain.Person]domain.SealedTokens
	bounded bool
}

func (m *memStore) SignIn(_ context.Context, a domain.ForgeAccount, t domain.SealedTokens, _ domain.SignInSession) error {
	m.pairs[a.Key()] = t
	return nil
}

func (m *memStore) RefreshReach(_ context.Context, _ domain.ForgeAccount, fn func(domain.Reach, domain.SealedTokens) (domain.Reach, error)) (domain.Reach, error) {
	return fn(domain.Reach{}, domain.SealedTokens{})
}

func (m *memStore) RefreshTokens(_ context.Context, a domain.ForgeAccount, fn func(domain.SealedTokens) (domain.SealedTokens, error)) error {
	cur, ok := m.pairs[a.Key()]
	if !ok {
		return nil
	}
	next, err := fn(cur)
	if err != nil {
		return err
	}
	m.pairs[a.Key()] = next
	return nil
}

func (m *memStore) EndSession(ctx context.Context, _ []byte) (domain.SealedTokens, bool, error) {
	if err := ctx.Err(); err != nil {
		return domain.SealedTokens{}, false, fmt.Errorf("end a session: %w", err)
	}
	_, m.bounded = ctx.Deadline()
	for who, pair := range m.pairs {
		delete(m.pairs, who)
		return pair, true, nil
	}
	return domain.SealedTokens{}, false, nil
}

func (m *memStore) EndAll(_ context.Context, a domain.ForgeAccount) error {
	delete(m.pairs, a.Key())
	return nil
}

type plainSealer struct{}

func (plainSealer) Seal(plain []byte) ([]byte, string, error) {
	return append([]byte(nil), plain...), "k1", nil
}
func (plainSealer) Open(sealed []byte, _ string) ([]byte, error) { return sealed, nil }

type rig struct {
	forge *forge
	store *memStore
	svc   *signin.Service
	now   time.Time
}

func newRig() *rig {
	r := &rig{
		forge: &forge{access: map[string]string{}, refresh: map[string]string{}},
		store: &memStore{pairs: map[domain.Person]domain.SealedTokens{}}, now: time.Now(),
	}
	r.svc = signin.New(r.forge, r.store, plainSealer{}, func() time.Time { return r.now })
	return r
}

func (r *rig) signIn(t *testing.T, login string) domain.ForgeAccount {
	t.Helper()
	_, a, err := r.svc.DeviceFinish(context.Background(), login)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestTokenForGivesThePersonTheirOwnForgeToken(t *testing.T) {
	r := newRig()
	a := r.signIn(t, "ana")
	token, err := r.svc.TokenFor(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if me, err := r.forge.Me(context.Background(), token); err != nil || me.Login != "ana" {
		t.Fatalf("the token belongs to %+v: %v", me, err)
	}
}

func TestTokenForRefreshesATokenNearItsEndBeforeGivingIt(t *testing.T) {
	r := newRig()
	ctx := context.Background()
	a := r.signIn(t, "ana")
	old, err := r.svc.TokenFor(ctx, a)
	if err != nil || r.forge.refreshes != 0 {
		t.Fatalf("token %q, refreshes %d: %v", old, r.forge.refreshes, err)
	}
	r.now = r.now.Add(6 * time.Minute)
	token, err := r.svc.TokenFor(ctx, a)
	if err != nil || token == old || r.forge.refreshes != 1 {
		t.Fatalf("token %q (was %q), refreshes %d: %v", token, old, r.forge.refreshes, err)
	}
	if me, err := r.forge.Me(ctx, token); err != nil || me.Login != "ana" {
		t.Fatalf("the new token belongs to %+v: %v", me, err)
	}
	if again, err := r.svc.TokenFor(ctx, a); err != nil || again != token || r.forge.refreshes != 1 {
		t.Fatalf("again %q, refreshes %d: %v", again, r.forge.refreshes, err)
	}
}

func TestTokenForSignsOutAPersonWhoseRefreshTheForgeRefuses(t *testing.T) {
	r := newRig()
	a := r.signIn(t, "ana")
	r.forge.deauthorize("ana")
	r.now = r.now.Add(6 * time.Minute)
	if _, err := r.svc.TokenFor(context.Background(), a); !errors.Is(err, domain.ErrSignedOut) {
		t.Fatalf("err %v, want signed out", err)
	}
	if _, kept := r.store.pairs[a.Key()]; kept {
		t.Fatal("the refused pair is still kept")
	}
}

func TestSignOutEndsTheSessionWhenTheBrowserIsGone(t *testing.T) {
	r := newRig()
	r.signIn(t, "ana")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.svc.SignOut(ctx, "session"); err != nil {
		t.Fatal(err)
	}
	if len(r.store.pairs) != 0 || len(r.forge.access) != 0 {
		t.Errorf("kept %d pairs and %d live tokens, want none", len(r.store.pairs), len(r.forge.access))
	}
	if !r.store.bounded {
		t.Error("the sign-out has no time limit")
	}
}

func TestTokenForSomeoneWithNoTokensIsSignedOut(t *testing.T) {
	r := newRig()
	_, err := r.svc.TokenFor(context.Background(), domain.ForgeAccount{Host: "github.com", ID: "99", Login: "nobody"})
	if !errors.Is(err, domain.ErrSignedOut) {
		t.Fatalf("err %v, want signed out", err)
	}
}
