package shadowforge_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
)

// made is a Try's shadow of acme/shop with try/fix pushed, as its proxy serves it.
func made(t *testing.T) *shadowforge.Shadow {
	t.Helper()
	sh, url := seeded(t, 0)
	dir, _ := work(t, try{shadow: url}, "try/fix")
	mustGit(t, dir, "push", "-q", "origin", "try/fix")
	return sh
}

// seeded is a Try's shadow of acme/shop whose pushed objects may take maxBundle bytes, and its clone URL.
func seeded(t *testing.T, maxBundle int64) (*shadowforge.Shadow, string) {
	t.Helper()
	up := forge(t)
	api := httptest.NewServer(&api{})
	t.Cleanup(api.Close)
	sh, err := shadowforge.Open(t.Context(), shadowforge.Seed{
		Dir: t.TempDir(), Repo: "acme/shop", Git: strings.TrimSuffix(up, "/acme/shop.git"), API: api.URL,
		Page: "https://moor.example/tasks/7/shadow", Token: func(context.Context) (string, error) { return token, nil }, Store: &memStore{}, MaxBundle: maxBundle, PullRequests: domain.AccessWrite,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.StripPrefix("/shadow", sh))
	t.Cleanup(srv.Close)
	return sh, srv.URL + "/shadow/github.com/acme/shop.git"
}

func call(sh *shadowforge.Shadow, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	sh.ServeHTTP(rec, httptest.NewRequest(method, "/api.github.com"+path, strings.NewReader(body)))
	return rec
}

func TestTheShadowListsTheBranchesTheTryPushedAndThePullRequestsItOpened(t *testing.T) {
	sh := made(t)
	if rec := call(sh, http.MethodPost, "/repos/acme/shop/pulls", `{"title":"Fix the shop","head":"try/fix","base":"main","body":"Adds fix.txt"}`); rec.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
	if rec := call(sh, http.MethodPost, "/repos/acme/shop/pulls/42/reviews", `{"body":"Ship it","event":"APPROVE"}`); rec.Code != http.StatusCreated {
		t.Fatalf("review: %d %s", rec.Code, rec.Body)
	}
	m, err := sh.Made(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Branches) != 1 || m.Branches[0].Name != "try/fix" || !slices.Equal(m.Branches[0].Subjects, []string{"fix"}) {
		t.Errorf("branches %+v, want try/fix with its one commit and none of the forge's own", m.Branches)
	}
	p, ok := m.Pull(42)
	if len(m.Pulls) != 1 || !ok || p.Title != "Fix the shop" || p.Head != "try/fix" || p.Base != "main" || p.Body != "Adds fix.txt" {
		t.Errorf("pulls %+v, want the one opened", m.Pulls)
	}
	if !strings.Contains(p.Diff, "+++ b/fix.txt") || len(p.Reviews) != 1 || p.Reviews[0].State != "APPROVED" {
		t.Errorf("pull 42 has diff %q and reviews %+v, want fix.txt and the approval", p.Diff, p.Reviews)
	}
}

func TestAShadowTheTryPushedNothingToMadeNothing(t *testing.T) {
	sh, _ := seeded(t, 0)
	m, err := sh.Made(t.Context())
	if err != nil || len(m.Branches) != 0 || len(m.Pulls) != 0 {
		t.Errorf("made %+v %v, want nothing", m, err)
	}
	if b, err := sh.Bundle(t.Context()); err != nil || b != nil {
		t.Errorf("the shadow bundles %d bytes %v with nothing pushed, want none", len(b), err)
	}
}

func TestARefusalNamesItsReasonInTheHeaderTheProxyReads(t *testing.T) {
	rec := call(made(t), http.MethodPost, "/repos/acme/shop/labels", `{"name":"bug"}`)
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-Deny-Reason") != "shadow_unsimulated" {
		t.Errorf("a label: %d %q, want a 403 marked shadow_unsimulated", rec.Code, rec.Header())
	}
}

// A push after which the Try's pushed objects would bundle past the cap is refused with the cap in its words, and
// the shadow keeps nothing of it.
func TestAPushPastTheBundleCapIsRefused(t *testing.T) {
	sh, url := seeded(t, 64)
	dir, _ := work(t, try{shadow: url}, "try/big")
	out, err := git(t, dir, "push", "-q", "origin", "try/big")
	if err == nil || !strings.Contains(out, "keeps at most 0 MiB of pushed objects") {
		t.Errorf("a push past the cap: %v %s, want it refused naming the cap", err, out)
	}
	if b, err := sh.Bundle(t.Context()); err != nil || b != nil {
		t.Errorf("the shadow bundles %d bytes %v after the refused push, want none", len(b), err)
	}
}

// wantAPIReadAuthorization checks the real API, behind a shadow whose read token is token, saw the shadow's read of the
// issues once, and that every call it saw, the shadow's own newest-issue read at open included, carried want as its
// Authorization. The repository is public, so the seed's clone asks for nothing.
func wantAPIReadAuthorization(t *testing.T, token, want string) {
	t.Helper()
	up := forgeBehind(t, 0, func(next http.Handler) http.Handler { return next })
	real := &api{}
	srv := httptest.NewServer(real)
	t.Cleanup(srv.Close)
	sh, err := shadowforge.Open(t.Context(), shadowforge.Seed{
		Dir: t.TempDir(), Repo: "acme/shop", Git: strings.TrimSuffix(up, "/acme/shop.git"), API: srv.URL,
		Page: "https://moor.example/tasks/7/shadow", Token: func(context.Context) (string, error) { return token, nil }, Store: &memStore{},
	})
	if err != nil {
		t.Fatal(err)
	}
	real.mu.Lock()
	opened := len(real.calls)
	real.mu.Unlock()
	if rec := call(sh, http.MethodGet, "/repos/acme/shop/issues", ""); rec.Code != http.StatusOK {
		t.Fatalf("read: %d %s", rec.Code, rec.Body)
	}
	real.mu.Lock()
	defer real.mu.Unlock()
	if reads := real.calls[opened:]; len(reads) != 1 || !strings.HasPrefix(reads[0], "GET /repos/acme/shop/issues ") {
		t.Errorf("the real API saw %q after the shadow opened, want the read of the issues once", reads)
	}
	for i, got := range real.auths {
		if got != want {
			t.Errorf("call %d, %s, carried Authorization %q, want %q", i, real.calls[i], got, want)
		}
	}
}

func TestAnAPIReadWithNoTokenSendsNoAuthorization(t *testing.T) {
	wantAPIReadAuthorization(t, "", "")
}

func TestAnAPIReadWithATokenSendsItAsTokenAuthorization(t *testing.T) {
	wantAPIReadAuthorization(t, token, "token "+token)
}
