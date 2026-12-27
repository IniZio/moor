package proxy_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// grantRig is the proxy of a task on example-org/shop-web whose GitHub rule allows its own repository's reads and
// whose grants, as the portal sends them, are grants. A fake GitHub takes every request that gets through.
func grantRig(t *testing.T, grants ...wire.APIGrant) *forgeRig {
	t.Helper()
	g := newForgeRig(t)
	gh := withCred(rule("github", "api.github.com", "GET /repos/{repo}/**"), "github", wire.Inject{Header: "Authorization", Form: "token {secret}"})
	pol := policy(2, gh)
	pol.APIGrants = grants
	pol.Ungranted = &wire.Ungranted{GrantedOnly: []string{"github"}, Granted: []wire.Repo{{Host: "github.com", Path: "example-org/shop-web"}, {Host: "github.com", Path: "example-org/shop-lib"}}}
	g.portal.set(pol)
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	return g
}

// repositoriesAsked are the repositories the proxy asked the portal a token for, when it named one.
func repositoriesAsked(f *fakePortal) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.repos {
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}

var libRead = wire.APIGrant{Host: "github.com", Path: "example-org/shop-lib", Actions: []string{"read"}}

func TestAGrantedReadOnAnotherRepositoryLetsItsAPIBeReadWithItsOwnToken(t *testing.T) {
	g := grantRig(t, libRead)
	if code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/example-org/shop-lib/contents/README.md", nil); code != http.StatusCreated {
		t.Fatalf("the read of the granted repository: %d %q, want the forge's answer", code, got)
	}
	if auths := g.forge.authorizations(); !slices.Equal(auths, []string{"token read-example-org/shop-lib"}) {
		t.Errorf("GitHub saw Authorization %q, want the token minted for shop-lib alone", auths)
	}
	if !slices.Equal(repositoriesAsked(g.portal), []string{"example-org/shop-lib"}) {
		t.Errorf("the portal was asked for tokens of %q, want shop-lib", repositoriesAsked(g.portal))
	}
}

func TestAGrantedReadRefusesAWriteThereAndAnyCallOnAThirdRepository(t *testing.T) {
	g := grantRig(t, libRead)
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/repos/example-org/shop-lib/pulls"},
		{http.MethodPatch, "/repos/example-org/shop-lib/pulls/3"},
		{http.MethodPost, "/repos/example-org/ui-kit/pulls"},
	} {
		code, got := g.sendTo(t, c.method, "https://api.github.com"+c.path, []byte("{}"))
		if code != http.StatusForbidden || len(got) < len("request_not_allowed") || got[:len("request_not_allowed")] != "request_not_allowed" {
			t.Errorf("%s %s: %d %q, want 403 request_not_allowed", c.method, c.path, code, got)
		}
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests, want none", n)
	}
}

func TestAPolicyWithNoAPIGrantsRefusesTheRepositoryAGrantWouldOpen(t *testing.T) {
	g := grantRig(t)
	code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/repos/example-org/shop-lib/contents/README.md", nil)
	if code != http.StatusForbidden || g.forge.calls() != 0 {
		t.Errorf("%d %q after %d calls, want a 403 and none", code, got, g.forge.calls())
	}
}

// An API read of another repository, as its clone, is refused with the lines that lead with the repository settings'
// read list. An API write there gets no such lines.
func TestAnAPIReadOfAnotherRepositoryIsRefusedWithTheRepositorySettingsReadListFirst(t *testing.T) {
	g := grantRig(t)
	kit := domain.Repo{Host: "github.com", Path: "example-org/ui-kit"}
	url := "https://api.github.com/repos/example-org/ui-kit/contents/README.md"
	want := "forge_not_granted " + domain.ForgeRefusal(kit, "", "GET", url, true)
	if code, got := g.sendTo(t, http.MethodGet, url, nil); code != http.StatusForbidden || got != want ||
		!strings.Contains(got, "Narrowest line: read: [github.com/example-org/ui-kit] in the repository settings\n") {
		t.Errorf("an API read of ui-kit: %d %q, want 403 with:\n%s", code, got, want)
	}
	if code, got := g.sendTo(t, http.MethodPost, "https://api.github.com/repos/example-org/ui-kit/pulls", []byte("{}")); code != http.StatusForbidden || strings.Contains(got, "repository settings") {
		t.Errorf("an API write to ui-kit: %d %q, want 403 without the read list", code, got)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests, want none", n)
	}
}
