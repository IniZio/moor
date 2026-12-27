package proxy_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// ungranted is the policy of a task on repo whose forge actions grant nothing, so the portal withheld its github
// credential: the rule names it, unset.
func ungranted(version int, host, repo string) wire.Policy {
	p := gitOnly(version, host)
	p.Repo.Path = repo
	p.Rules[0].Set = false
	p.Ungranted = &wire.Ungranted{Spec: "pr-evidence", Credentials: []string{"github"}}
	return p
}

// newForge stands in for GitHub's answer to a fetch with no credential: 401 for the private repository
// example-org/shop-web, and a ref listing for any public one. The proxy may not import the fake GitHub.
func newForge(t *testing.T) string {
	t.Helper()
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/example-org/shop-web.git/") && r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") != "" {
			http.Error(w, "a credential reached the forge", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		_, _ = w.Write([]byte("001e# service=git-upload-pack\n0000"))
	}))
	t.Cleanup(forge.Close)
	return localhost(forge)
}

func TestAFetchOfATaskGrantedNoForgeActionIsRefusedOnAPrivateRepositoryWithTheFourLines(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := newForge(t)
	g.portal.set(ungranted(1, host, "example-org/shop-web"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/shop-web.git/info/refs?service=git-upload-pack", nil)
	want := domain.ForgeRefusal(domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, "pr-evidence", "git clone", "http://"+host+"/example-org/shop-web.git", false)
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "forge_not_granted" || resp.Header.Get("WWW-Authenticate") != "" || body != want {
		t.Fatalf("%s %q %q, want 403 forge_not_granted with:\n%s", resp.Status, resp.Header.Get("X-Deny-Reason"), body, want)
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	if r := g.portal.reports()[0]; r.Reason != "forge_not_granted" || r.Rule != "github-git" || r.Entry != "" {
		t.Errorf("report %+v, want forge_not_granted on github-git with no entry", r)
	}
}

func TestAFetchOfATaskGrantedNoForgeActionPassesWithNoCredentialOnAPublicRepository(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := newForge(t)
	g.portal.set(ungranted(1, host, "example-org/site"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	placeholder := http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:moor-placeholder-github-git"))}}
	if resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/site.git/info/refs?service=git-upload-pack", placeholder); resp.StatusCode != http.StatusOK {
		t.Fatalf("a public fetch: %s %s, want the forge's 200", resp.Status, body)
	}
	if n := len(g.portal.reports()); n != 0 {
		t.Errorf("%d reports, want none", n)
	}
}

func TestAFetchGetsTheGitHubCredentialOnlyForARepositoryThePolicyGrants(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := newForge(t)
	p := gitOnly(1, host, "example-org/ui-kit")
	p.Rules[0].Allow = append(p.Rules[0].Allow, "GET /{allowed}.git/info/refs")
	p.Ungranted = &wire.Ungranted{Spec: "pr-evidence", GrantedOnly: []string{"github"}, Granted: []wire.Repo{{Host: "github.com", Path: "example-org/ui-kit"}}}
	g.portal.set(p)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	do(t, g.client, "GET", "http://"+host+"/example-org/ui-kit.git/info/refs?service=git-upload-pack", nil)
	if asked := g.portal.askedFor(); len(asked) != 1 || asked[0] != "github" {
		t.Fatalf("the proxy asked for %v, want the github credential for the granted ui-kit", asked)
	}
	resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/shop-web.git/info/refs?service=git-upload-pack", nil)
	if resp.Header.Get("X-Deny-Reason") != "forge_not_granted" || !strings.Contains(body, "repository github.com/example-org/shop-web:") || len(g.portal.askedFor()) != 1 {
		t.Fatalf("a fetch of the ungranted shop-web: %s %s, asked %v", resp.Status, body, g.portal.askedFor())
	}
}

func TestAFetchOffTheReadSetGetsTheFourLinesAndAPublicOneAnEntryPassesReachesTheForge(t *testing.T) {
	g := newRig(t, wire.Policy{})
	host := newForge(t)
	p := gitOnly(1, host)
	p.Rules[0].Allow = append(p.Rules[0].Allow, "GET /{allowed}.git/info/refs")
	p.Ungranted = &wire.Ungranted{GrantedOnly: []string{"github"}, Granted: []wire.Repo{{Host: "github.com", Path: "example-org/shop-web"}}}
	g.portal.set(p)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/secret-lib.git/info/refs?service=git-upload-pack", nil)
	want := domain.ForgeRefusal(domain.Repo{Host: "github.com", Path: "example-org/secret-lib"}, "", "git clone", "http://"+host+"/example-org/secret-lib.git", true)
	if resp.Header.Get("X-Deny-Reason") != "forge_not_granted" || body != want {
		t.Errorf("a fetch off the read set: %s %q %s, want forge_not_granted with:\n%s", resp.Status, resp.Header.Get("X-Deny-Reason"), body, want)
	}
	open := ungranted(2, host, "example-org/shop-web")
	open.Rules[0].Allow = append(open.Rules[0].Allow, "GET /example-org/site.git/info/refs")
	g.portal.set(open)
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	if resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/site.git/info/refs?service=git-upload-pack", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("a public fetch an entry passes: %s %s, want the forge's 200", resp.Status, body)
	}
}
