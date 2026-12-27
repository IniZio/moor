package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// releasePath is a public repository's release that the task's own repository, example-org/shop-web, is not.
const releasePath = "/repos/highlightjs/highlight.js/releases/tags/11.13.0"

// publicGitHub answers as GitHub's API does: 401 Bad credentials for a token it does not know, such as a placeholder
// or one the client made up, and a public read for a request with no token or the proxy's own value.
type publicGitHub struct {
	mu    sync.Mutex
	auths []string
}

func (g *publicGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	g.mu.Lock()
	g.auths = append(g.auths, auth)
	g.mu.Unlock()
	if auth != "" && !strings.HasSuffix(auth, value) && !strings.Contains(auth, "read-") {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		return
	}
	_, _ = w.Write([]byte(`{"name":"11.13.0"}`))
}

func (g *publicGitHub) seen() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.auths...)
}

// githubRig runs the proxy under the organisation's github-api rule, which adds the github credential on the task's own
// repository, plus extra, with publicGitHub in GitHub's place. A measured rig is a task a Try measures.
func githubRig(t *testing.T, measured bool, extra ...wire.PolicyRule) (*rig, *publicGitHub) {
	t.Helper()
	gh := &publicGitHub{}
	up := httptest.NewTLSServer(gh)
	t.Cleanup(up.Close)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	sh := &fakeShadow{}
	g := newRig(t, wire.Policy{}, func(c *proxy.Config) {
		c.Upstream, c.Shadow = &tls.Config{RootCAs: roots, ServerName: "example.com"}, sh.open
	})
	proxy.ForgeAt(g.p, hostPort(up))
	api := withCred(rule("github-api", "api.github.com", "GET /repos/{repo}/**", "GET|POST /repos/{repo}/pulls", "POST /graphql", "GET /advisories/**"),
		"github", wire.Inject{Header: "Authorization", Form: "token {secret}"})
	pol := policy(2, append([]wire.PolicyRule{api}, extra...)...)
	if measured {
		pol.ReadOnly, pol.Copies = true, []wire.PolicyCopy{{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, PullRequests: "write"}}
	}
	g.portal.set(pol)
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	return g, gh
}

// ghGet is a GET of GitHub's API as gh api sends it: with GH_TOKEN as its token.
func ghGet(t *testing.T, g *rig, path, ghToken string) (int, string) {
	t.Helper()
	resp, body := do(t, g.client, http.MethodGet, "https://api.github.com"+path, http.Header{"Authorization": {"token " + ghToken}})
	return resp.StatusCode, resp.Header.Get("X-Deny-Reason") + " " + body
}

// taskHost is a task spec's line for GitHub's API, which carries no credential.
func taskHost() wire.PolicyRule {
	return rule("task-host", "api.github.com", "GET /repos/highlightjs/highlight.js/**")
}

// A read of another public repository that only a task spec's line passes goes to GitHub with no token: the Box's
// placeholder is no credential, and GitHub answers a token it does not know with 401 Bad credentials.
func TestAPublicReadATaskHostPassesReachesGitHubWithNoToken(t *testing.T) {
	for _, measured := range []bool{false, true} {
		g, gh := githubRig(t, measured, taskHost())
		code, got := ghGet(t, g, releasePath, "moor-placeholder-github-api")
		if code != http.StatusOK || len(gh.seen()) != 1 || gh.seen()[0] != "" {
			t.Errorf("measured %v: %d %q, GitHub saw %q, want the public read with no token", measured, code, got, gh.seen())
		}
	}
}

// A token the client made up never reaches a host whose credential the proxy owns, on a request no credential goes on.
func TestATokenTheClientWroteNeverReachesACredentialedHostBare(t *testing.T) {
	g, gh := githubRig(t, false, taskHost())
	ghGet(t, g, releasePath, "ghp_madeup")
	if seen := gh.seen(); len(seen) != 1 || seen[0] != "" {
		t.Errorf("GitHub saw %q, want no token", seen)
	}
}

// A nested container gets no credential, and its placeholder does not reach GitHub either: the read goes as anyone's.
func TestANestedContainersPlaceholderNeverReachesGitHub(t *testing.T) {
	g, gh := githubRig(t, false)
	placeholder := http.Header{"Authorization": {"token moor-placeholder-github-api"}}
	code, got := nestedSendHeader(t, &forgeRig{rig: g}, http.MethodGet, "https://api.github.com/repos/example-org/shop-web/releases", placeholder)
	if code != http.StatusOK {
		t.Errorf("%d %q, want the public read", code, got)
	}
	if seen := gh.seen(); len(seen) != 1 || seen[0] != "" {
		t.Errorf("GitHub saw %q, want no token", seen)
	}
}

// On the task's own repository the rule's credential replaces the token the client wrote.
func TestTheOwnRepositoryGetsTheRuleCredentialInPlaceOfTheClientToken(t *testing.T) {
	g, gh := githubRig(t, false)
	if code, got := ghGet(t, g, "/repos/example-org/shop-web/releases", "ghp_madeup"); code != http.StatusOK {
		t.Errorf("%d %q, want the read", code, got)
	}
	if seen := gh.seen(); len(seen) != 1 || seen[0] != "token "+value {
		t.Errorf("GitHub saw %q, want the rule's credential", seen)
	}
}

// With no line for it, a read of another repository is refused for every task, measured or not, with a row and the
// refusal text that names the entry to add in Settings. GitHub sees nothing.
func TestAPublicReadNoRuleAllowsIsRefusedWithARow(t *testing.T) {
	for _, measured := range []bool{false, true} {
		g, gh := githubRig(t, measured)
		code, got := ghGet(t, g, releasePath, "moor-placeholder-github-api")
		if code != http.StatusForbidden || !strings.HasPrefix(got, "request_not_allowed ") || !strings.Contains(got, "GET "+releasePath) {
			t.Errorf("measured %v: %d %q, want a 403 naming the entry to add", measured, code, got)
		}
		waitFor(t, "the row", func() bool { return len(g.portal.reports()) == 1 })
		if r := g.portal.reports()[0]; r.Reason != "request_not_allowed" || r.Rule != "github-api" || r.Entry == "" {
			t.Errorf("measured %v: row %+v, want request_not_allowed on github-api with an entry", measured, r)
		}
		if n := len(gh.seen()); n != 0 {
			t.Errorf("measured %v: GitHub saw %d requests, want none", measured, n)
		}
	}
}
