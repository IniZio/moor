package signin_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/signin"
)

// githubUser is GitHub's user authorization for a connect: the challenge each authorize address carried, who the one
// good code is for, and the tokens revoked after.
type githubUser struct {
	domain.Identity
	account    domain.ForgeAccount
	challenge  string
	exchanges  int
	revoked    []string
	meBroken   bool
	refuseCode bool
	// onMe runs when the token is read, as a browser that leaves mid-request; revokeErrs are the revokes' contexts' errors.
	onMe       func()
	revokeErrs []error
}

func (g *githubUser) AuthorizeURL(state, challenge string) string {
	g.challenge = challenge
	return "https://github.example/login/oauth/authorize?" + url.Values{"state": {state}, "code_challenge": {challenge}}.Encode()
}

func (g *githubUser) Exchange(_ context.Context, code, verifier string) (domain.UserTokens, error) {
	g.exchanges++
	sum := sha256.Sum256([]byte(verifier))
	if g.refuseCode || code != "good" || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		return domain.UserTokens{}, domain.ErrTokenRefused
	}
	return domain.UserTokens{Access: "ghu_proof"}, nil
}

func (g *githubUser) Me(_ context.Context, token string) (domain.ForgeAccount, error) {
	if g.onMe != nil {
		g.onMe()
	}
	if g.meBroken || token != "ghu_proof" {
		return domain.ForgeAccount{}, errors.New("bad credentials")
	}
	return g.account, nil
}

func (g *githubUser) Revoke(ctx context.Context, t domain.UserTokens) error {
	g.revoked = append(g.revoked, t.Access)
	g.revokeErrs = append(g.revokeErrs, ctx.Err())
	return nil
}

type links map[domain.Account]domain.Person

func (l links) Link(_ context.Context, a domain.Account, p domain.Person, _ time.Time) error {
	for k, who := range l {
		if k.Surface == a.Surface && k.ID == a.ID {
			if who != p {
				return domain.ErrAccountTaken
			}
			delete(l, k)
		}
	}
	l[a] = p
	return nil
}

func (l links) AccountsOf(_ context.Context, p domain.Person) ([]domain.Account, error) {
	var out []domain.Account
	for a, who := range l {
		if who == p {
			out = append(out, a)
		}
	}
	return out, nil
}

func (l links) PersonOf(_ context.Context, a domain.Account) (domain.Person, bool, error) {
	for k, who := range l {
		if k.Surface == a.Surface && k.ID == a.ID {
			return who, true, nil
		}
	}
	return "", false, nil
}

func (l links) Unlink(_ context.Context, p domain.Person, a domain.Account) error {
	for k, who := range l {
		if k.Surface == a.Surface && k.ID == a.ID && who == p {
			delete(l, k)
			return nil
		}
	}
	return domain.ErrNotFound
}

type connectRig struct {
	gh    *githubUser
	links links
	svc   *signin.Connect
	now   time.Time
}

const mia domain.Person = "mia@example.com"

func newConnectRig() *connectRig {
	r := &connectRig{gh: &githubUser{account: domain.ForgeAccount{Host: "github.com", ID: "1234", Login: "kai"}}, links: links{}, now: time.Unix(1_000_000, 0)}
	r.svc = signin.NewConnect(r.gh, r.links, plainSealer{}, func() time.Time { return r.now })
	return r
}

// begin starts a connect as who and gives the cookie and the state GitHub would send back.
func (r *connectRig) begin(t *testing.T, who domain.Person, ret string) (cookie, state string) {
	t.Helper()
	cookie, to, err := r.svc.Begin(context.Background(), who, ret)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(to)
	if err != nil || u.Query().Get("state") == "" {
		t.Fatalf("authorize address %q: %v", to, err)
	}
	return cookie, u.Query().Get("state")
}

func TestConnectingLinksTheAccountGitHubProvesToThePersonWhoBegan(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	cookie, state := r.begin(t, mia, "/from/github/comments/9")
	a, ret, err := r.svc.Finish(context.Background(), mia, cookie, state, "good")
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Account{Surface: domain.SurfaceGitHub, ID: "1234", Login: "kai"}
	if a != want || ret != "/from/github/comments/9" {
		t.Errorf("Finish = %+v back to %q", a, ret)
	}
	if got := r.links[want]; got != mia {
		t.Errorf("the account is linked to %q, want %q", got, mia)
	}
}

func TestTheTokenThatProvedTheAccountIsRevoked(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	cookie, state := r.begin(t, mia, "/")
	if _, _, err := r.svc.Finish(context.Background(), mia, cookie, state, "good"); err != nil {
		t.Fatal(err)
	}
	if len(r.gh.revoked) != 1 || r.gh.revoked[0] != "ghu_proof" {
		t.Errorf("%d tokens revoked, want the proof token once", len(r.gh.revoked))
	}
}

func TestTheTokenIsRevokedWhenTheBrowserLeavesMidConnect(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.gh.onMe = cancel
	cookie, state := r.begin(t, mia, "/")
	_, _, _ = r.svc.Finish(ctx, mia, cookie, state, "good")
	if len(r.gh.revokeErrs) != 1 || r.gh.revokeErrs[0] != nil {
		t.Fatalf("the revoke ran with a request context that ended: %v", r.gh.revokeErrs)
	}
}

func TestAStateThatIsNotTheCookiesLinksNothingAndAsksGitHubNothing(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	cookie, state := r.begin(t, mia, "/")
	other, _ := r.begin(t, mia, "/")
	for name, c := range map[string]struct{ cookie, state string }{
		"another state":      {cookie, state + "x"},
		"no state":           {cookie, ""},
		"no cookie":          {"", state},
		"a cookie of nobody": {"not-a-cookie", state},
		"another cookie":     {other, state},
	} {
		if _, _, err := r.svc.Finish(context.Background(), mia, c.cookie, c.state, "good"); !errors.Is(err, domain.ErrSignInState) {
			t.Errorf("%s: %v, want ErrSignInState", name, err)
		}
	}
	if len(r.links) != 0 || r.gh.exchanges != 0 {
		t.Errorf("%d links and %d exchanges after refused states", len(r.links), r.gh.exchanges)
	}
}

func TestACookieIsForTheOnePersonWhoBegan(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	cookie, state := r.begin(t, mia, "/")
	if _, _, err := r.svc.Finish(context.Background(), "lee@example.com", cookie, state, "good"); !errors.Is(err, domain.ErrSignInState) {
		t.Fatalf("another person finished it: %v", err)
	}
	if len(r.links) != 0 {
		t.Errorf("links %v", r.links)
	}
}

func TestAConnectEndsAfterTenMinutes(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	cookie, state := r.begin(t, mia, "/")
	r.now = r.now.Add(10 * time.Minute)
	if _, _, err := r.svc.Finish(context.Background(), mia, cookie, state, "good"); !errors.Is(err, domain.ErrSignInState) {
		t.Fatalf("a late finish: %v", err)
	}
	r2 := newConnectRig()
	cookie, state = r2.begin(t, mia, "/")
	r2.now = r2.now.Add(9 * time.Minute)
	if _, _, err := r2.svc.Finish(context.Background(), mia, cookie, state, "good"); err != nil {
		t.Fatalf("a finish in time: %v", err)
	}
}

func TestACookieOfAnotherKindIsNotAConnect(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	_, state := r.begin(t, mia, "/")
	plain, err := json.Marshal(map[string]any{"k": "oidc-pending", "s": state, "v": "v", "r": "/", "p": mia, "t": r.now})
	if err != nil {
		t.Fatal(err)
	}
	sealed, keyID, _ := plainSealer{}.Seal(plain)
	cookie := keyID + "." + base64.RawURLEncoding.EncodeToString(sealed)
	if _, _, err := r.svc.Finish(context.Background(), mia, cookie, state, "good"); !errors.Is(err, domain.ErrSignInState) {
		t.Fatalf("a sign-in cookie finished a connect: %v", err)
	}
}

func TestAnAccountWithNoIDIsNotLinked(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	r.gh.account.ID = ""
	cookie, state := r.begin(t, mia, "/")
	if _, _, err := r.svc.Finish(context.Background(), mia, cookie, state, "good"); err == nil {
		t.Fatal("finished with an account that has no id")
	}
	if len(r.links) != 0 {
		t.Errorf("links %v", r.links)
	}
}

func TestACodeGitHubRefusesLinksNothing(t *testing.T) {
	t.Parallel()
	for name, code := range map[string]string{"no code": "", "a bad code": "bad"} {
		r := newConnectRig()
		cookie, state := r.begin(t, mia, "/")
		if _, _, err := r.svc.Finish(context.Background(), mia, cookie, state, code); !errors.Is(err, domain.ErrTokenRefused) {
			t.Errorf("%s: %v, want ErrTokenRefused", name, err)
		}
		if len(r.links) != 0 {
			t.Errorf("%s: links %v", name, r.links)
		}
	}
}

func TestAnAccountGitHubWillNotNameLinksNothingAndTheTokenIsStillRevoked(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	r.gh.meBroken = true
	cookie, state := r.begin(t, mia, "/")
	if _, _, err := r.svc.Finish(context.Background(), mia, cookie, state, "good"); err == nil {
		t.Fatal("finished with no account")
	}
	if len(r.links) != 0 || len(r.gh.revoked) != 1 {
		t.Errorf("links %v, %d tokens revoked", r.links, len(r.gh.revoked))
	}
}

func TestAPersonSeesAndDropsOnlyTheirOwnGitHubAccounts(t *testing.T) {
	t.Parallel()
	r := newConnectRig()
	mine := domain.Account{Surface: domain.SurfaceGitHub, ID: "1", Login: "kai"}
	hers := domain.Account{Surface: domain.SurfaceGitHub, ID: "2", Login: "lee"}
	slack := domain.Account{Surface: "slack", ID: "3", Login: "kai"}
	r.links[mine], r.links[hers], r.links[slack] = mia, "lee@example.com", mia
	got, err := r.svc.Linked(context.Background(), mia)
	if err != nil || len(got) != 1 || got[0] != mine {
		t.Fatalf("Linked = %+v, %v; want only %v", got, err, mine)
	}
	if err := r.svc.Disconnect(context.Background(), mia, "2"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("dropping another person's account = %v", err)
	}
	if err := r.svc.Disconnect(context.Background(), mia, "1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.links[mine]; ok || len(r.links) != 2 {
		t.Errorf("links after the disconnect: %v", r.links)
	}
}
