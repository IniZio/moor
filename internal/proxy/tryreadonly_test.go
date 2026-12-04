package proxy_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// readOnlyRig is the forge rig under the policy of a task a Try measures, whose rules would pass every write, and a
// push to another forge.
func readOnlyRig(t *testing.T) *forgeRig {
	t.Helper()
	g := newForgeRig(t)
	api := rule("github", "api.github.com", "GET /repos/{repo}/**", "POST /graphql", "POST /repos/{repo}/**")
	api.GraphQLMutations = []string{"createPullRequest"}
	git := rule("git", "github.com", "GET|POST /{repo}.git/**")
	other := rule("gitlab", "gitlab.com", "GET|POST /{repo}.git/**")
	pol := policy(2, api, git, other)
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

// shadow answers as a Try's shadow forge: it refuses a label, which it does not simulate, and takes the rest.
func (f *fakePortal) shadow(w http.ResponseWriter, r *http.Request) {
	f.shadowed = append(f.shadowed, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
	if strings.HasSuffix(r.URL.Path, "/labels") {
		w.Header().Set("X-Deny-Reason", "shadow_unsimulated")
		http.Error(w, "moor does not simulate POST /repos/example-org/shop-web/labels", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, `{"number":101,"title":"Fix checkout","html_url":"https://portal.example.test/tasks/7/shadow/pulls/101"}`)
}

func (f *fakePortal) shadowCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.shadowed...)
}

func (f *forge) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen
}

// A measured task's writes and reads of its own repository on GitHub go to its Try's shadow forge in the portal,
// with the proxy's own token in place of any credential, and the forge sees none of them.
func TestATaskATryMeasuresWritesToItsShadowAndTheForgeSeesNothing(t *testing.T) {
	g := readOnlyRig(t)
	for _, c := range []struct {
		name, method, url string
		body              []byte
	}{
		{"a push", http.MethodPost, "https://github.com/example-org/shop-web.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix"))},
		{"a fetch", http.MethodGet, "https://github.com/example-org/shop-web.git/info/refs?service=git-upload-pack", nil},
		{"a pull request over REST", http.MethodPost, "https://api.github.com/repos/example-org/shop-web/pulls", []byte("{}")},
		{"a pull request over GraphQL", http.MethodPost, "https://api.github.com/graphql", ghGraphQL(t, ghCreatePR, map[string]any{"title": "x"})},
		{"a read of it", http.MethodGet, "https://api.github.com/repos/example-org/shop-web/pulls/101", nil},
	} {
		if code, got := g.sendTo(t, c.method, c.url, c.body); code != http.StatusCreated {
			t.Errorf("%s: %d %q, want the shadow's answer", c.name, code, got)
		}
	}
	want := []string{
		"POST /internal/shadow/7/github.com/example-org/shop-web.git/git-receive-pack Bearer " + token,
		"GET /internal/shadow/7/github.com/example-org/shop-web.git/info/refs?service=git-upload-pack Bearer " + token,
		"POST /internal/shadow/7/api.github.com/repos/example-org/shop-web/pulls Bearer " + token,
		"POST /internal/shadow/7/api.github.com/graphql Bearer " + token,
		"GET /internal/shadow/7/api.github.com/repos/example-org/shop-web/pulls/101 Bearer " + token,
	}
	if got := g.portal.shadowCalls(); !slices.Equal(got, want) {
		t.Errorf("the shadow saw\n%q\nwant\n%q", got, want)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("the forge saw %d requests, want none", n)
	}
	if n := len(g.portal.reports()); n != 0 {
		t.Errorf("%d refusals reported, want none", n)
	}
}

// A write the shadow does not simulate is refused with shadow_unsimulated and reported, and so is a push to a forge
// the shadow does not stand in for.
func TestAWriteTheShadowDoesNotSimulateIsRefusedAndReported(t *testing.T) {
	g := readOnlyRig(t)
	for _, c := range []struct {
		name, method, url string
		body              []byte
	}{
		{"a label", http.MethodPost, "https://api.github.com/repos/example-org/shop-web/labels", []byte(`{"name":"bug"}`)},
		{"a push to another forge", http.MethodPost, "https://gitlab.com/example-org/shop-web.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix"))},
	} {
		code, got := g.sendTo(t, c.method, c.url, c.body)
		if code != http.StatusForbidden || !strings.HasPrefix(got, "shadow_unsimulated ") {
			t.Errorf("%s: %d %q, want a 403 saying the Try does not simulate it", c.name, code, got)
		}
	}
	waitFor(t, "the two reports", func() bool { return len(g.portal.reports()) == 2 })
	for _, r := range g.portal.reports() {
		if r.Reason != "shadow_unsimulated" {
			t.Errorf("report %+v, want shadow_unsimulated", r)
		}
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("the forge saw %d requests, want none", n)
	}
}

// Reads of what the shadow does not hold, another repository's, go to the forge as before.
func TestATaskATryMeasuresStillReadsOtherRepositoriesFromTheForge(t *testing.T) {
	g := readOnlyRig(t)
	pol := g.portal.policy
	pol.Version = 3
	pol.Rules[0].Allow = append(pol.Rules[0].Allow, "GET /users/**")
	g.portal.set(pol)
	waitFor(t, "version 3", func() bool { return g.p.Refresh(context.Background()) == nil })
	if code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/users/ana", nil); code == http.StatusForbidden {
		t.Errorf("%d %q, want it to reach the forge", code, got)
	}
	if n := g.forge.calls(); n != 1 || len(g.portal.shadowCalls()) != 0 {
		t.Errorf("the forge saw %d and the shadow %q, want the forge to take the read", n, g.portal.shadowCalls())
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
	if len(g.portal.shadowCalls()) != 0 || g.forge.calls() != 1 {
		t.Errorf("the shadow saw %q, want the forge to take the Run's write", g.portal.shadowCalls())
	}
}
