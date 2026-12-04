package proxy_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// readOnlyRig is the forge rig under the policy of a task a Try measures, whose rules would pass every write.
func readOnlyRig(t *testing.T) *forgeRig {
	t.Helper()
	g := newForgeRig(t)
	api := rule("github", "api.github.com", "GET /repos/{repo}/**", "POST /graphql", "POST /repos/{repo}/**")
	api.GraphQLMutations = []string{"createPullRequest"}
	git := rule("git", "github.com", "GET|POST /{repo}.git/**")
	pol := policy(2, api, git)
	pol.ReadOnly = true
	g.portal.set(pol)
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	return g
}

func (g *forgeRig) sendTo(t *testing.T, method, u string, body []byte) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, u, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("X-Deny-Reason") + " " + string(b)
}

func TestATaskATryMeasuresNeverWritesToTheForge(t *testing.T) {
	g := readOnlyRig(t)
	for name, c := range map[string]struct {
		method, url string
		body        []byte
	}{
		"a push":                      {http.MethodPost, "https://github.com/example-org/shop-web.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix"))},
		"a pull request over REST":    {http.MethodPost, "https://api.github.com/repos/example-org/shop-web/pulls", []byte("{}")},
		"a pull request over GraphQL": {http.MethodPost, "https://api.github.com/graphql", ghGraphQL(t, ghCreatePR, map[string]any{"title": "x"})},
	} {
		code, got := g.sendTo(t, c.method, c.url, c.body)
		if code != http.StatusForbidden || !strings.HasPrefix(got, "shadow_unsimulated ") || !strings.Contains(got, "measured by a Try") {
			t.Errorf("%s: %d %q, want a 403 saying the Try only reads", name, code, got)
		}
	}
	waitFor(t, "the three reports", func() bool { return len(g.portal.reports()) == 3 })
	for _, r := range g.portal.reports() {
		if r.Reason != "shadow_unsimulated" {
			t.Errorf("report %+v, want shadow_unsimulated", r)
		}
	}
}

func TestATaskATryMeasuresStillReadsTheForge(t *testing.T) {
	g := readOnlyRig(t)
	for name, c := range map[string]struct {
		method, url string
		body        []byte
	}{
		"its contents": {http.MethodGet, "https://api.github.com/repos/example-org/shop-web/contents/README.md", nil},
		"a fetch":      {http.MethodPost, "https://github.com/example-org/shop-web.git/git-upload-pack", []byte("0000")},
		"a query":      {http.MethodPost, "https://api.github.com/graphql", []byte(`{"query":"query { viewer { login } }"}`)},
	} {
		if code, got := g.sendTo(t, c.method, c.url, c.body); code == http.StatusForbidden {
			t.Errorf("%s: %d %q, want it to reach the forge", name, code, got)
		}
	}
}

// A normal task's policy, the same rules without read_only, passes the same push to the forge.
func TestARunOfTheSameRulesStillWrites(t *testing.T) {
	g := readOnlyRig(t)
	pol := g.portal.policy
	pol.Version, pol.ReadOnly = 3, false
	g.portal.set(pol)
	waitFor(t, "version 3", func() bool { return g.p.Refresh(context.Background()) == nil })
	if code, got := g.sendTo(t, http.MethodPost, "https://api.github.com/repos/example-org/shop-web/pulls", []byte("{}")); code != http.StatusCreated {
		t.Errorf("%d %q, want the pull request opened", code, got)
	}
}
