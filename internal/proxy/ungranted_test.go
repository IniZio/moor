package proxy_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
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

func TestAFetchOfATaskGrantedNoForgeActionIsRefusedOnAPrivateRepositoryWithTheFourLines(t *testing.T) {
	forge := githubtest.NewForTest(t)
	forge.SetPrivate("example-org/shop-web")
	g := newRig(t, wire.Policy{})
	host := "localhost:" + forge.URL()[strings.LastIndex(forge.URL(), ":")+1:]
	g.portal.set(ungranted(1, host, "example-org/shop-web"))
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/shop-web.git/info/refs?service=git-upload-pack", nil)
	want := domain.ForgeRefusal(domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, "pr-evidence", "git clone", "http://"+host+"/example-org/shop-web.git")
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "forge_not_granted" || resp.Header.Get("WWW-Authenticate") != "" || body != want {
		t.Fatalf("%s %q %q, want 403 forge_not_granted with:\n%s", resp.Status, resp.Header.Get("X-Deny-Reason"), body, want)
	}
	waitFor(t, "the report", func() bool { return len(g.portal.reports()) == 1 })
	if r := g.portal.reports()[0]; r.Reason != "forge_not_granted" || r.Rule != "github-git" || r.Entry != "" {
		t.Errorf("report %+v, want forge_not_granted on github-git with no entry", r)
	}
}

func TestAFetchOfATaskGrantedNoForgeActionPassesWithNoCredentialOnAPublicRepository(t *testing.T) {
	forge := githubtest.NewForTest(t)
	forge.SetPrivate("example-org/shop-web")
	g := newRig(t, wire.Policy{})
	host := "localhost:" + forge.URL()[strings.LastIndex(forge.URL(), ":")+1:]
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
