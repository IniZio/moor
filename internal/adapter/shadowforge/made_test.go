package shadowforge_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
)

// made is a Try's shadow of acme/shop with try/fix pushed and the forge whose page the Try page reads.
func made(t *testing.T) (*shadowforge.Git, *shadowforge.Forge) {
	t.Helper()
	g, err := shadowforge.SeedGit(t.Context(), t.TempDir(), forge(t), token)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	dir, _ := work(t, try{shadow: srv.URL + "/acme/shop.git"}, "try/fix")
	mustGit(t, dir, "push", "-q", "origin", "try/fix")
	return g, shadowforge.NewForge("acme/shop", g, "https://moor.example/tasks/7/shadow", &api{})
}

func TestTheShadowListsTheBranchesTheTryPushedAndThePullRequestsItOpened(t *testing.T) {
	g, f := made(t)
	branches, err := g.Branches(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 1 || branches[0].Name != "try/fix" || !slices.Equal(branches[0].Subjects, []string{"fix"}) {
		t.Errorf("branches %+v, want try/fix with its one commit and none of the forge's own", branches)
	}
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/repos/acme/shop/pulls", strings.NewReader(`{"title":"Fix the shop","head":"try/fix","base":"main","body":"Adds fix.txt"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
	pulls := f.Pulls()
	if len(pulls) != 1 || pulls[0].Number != 42 || pulls[0].Title != "Fix the shop" || pulls[0].Head != "try/fix" || pulls[0].Body != "Adds fix.txt" {
		t.Errorf("pulls %+v, want the one opened", pulls)
	}
	diff, ok, err := f.Diff(t.Context(), 42)
	if err != nil || !ok || !strings.Contains(diff, "+++ b/fix.txt") {
		t.Errorf("diff of 42: %v %v %q", ok, err, diff)
	}
	if _, ok, _ := f.Diff(t.Context(), 7); ok {
		t.Error("the shadow gave a diff of a pull request it did not open")
	}
}

func TestARefusalNamesItsReasonInTheHeaderTheProxyReads(t *testing.T) {
	_, f := made(t)
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/repos/acme/shop/labels", strings.NewReader(`{"name":"bug"}`)))
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-Deny-Reason") != "shadow_unsimulated" {
		t.Errorf("a label: %d %q, want a 403 marked shadow_unsimulated", rec.Code, rec.Header())
	}
}
