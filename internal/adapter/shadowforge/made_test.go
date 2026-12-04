package shadowforge_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
)

// made is a Try's shadow of acme/shop with try/fix pushed, as its proxy serves it.
func made(t *testing.T) *shadowforge.Shadow {
	t.Helper()
	up := forge(t)
	api := httptest.NewServer(&api{})
	t.Cleanup(api.Close)
	sh, err := shadowforge.Open(t.Context(), shadowforge.Seed{
		Dir: t.TempDir(), Repo: "acme/shop", Git: strings.TrimSuffix(up, "/acme/shop.git"), API: api.URL,
		Page: "https://moor.example/tasks/7/shadow", Token: func(context.Context) (string, error) { return token, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.StripPrefix("/shadow", sh))
	t.Cleanup(srv.Close)
	dir, _ := work(t, try{shadow: srv.URL + "/shadow/github.com/acme/shop.git"}, "try/fix")
	mustGit(t, dir, "push", "-q", "origin", "try/fix")
	return sh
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

func TestARefusalNamesItsReasonInTheHeaderTheProxyReads(t *testing.T) {
	rec := call(made(t), http.MethodPost, "/repos/acme/shop/labels", `{"name":"bug"}`)
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-Deny-Reason") != "shadow_unsimulated" {
		t.Errorf("a label: %d %q, want a 403 marked shadow_unsimulated", rec.Code, rec.Header())
	}
}
