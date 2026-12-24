package proxy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// readOnlyRig is the forge rig under the policy of a task a Try measures, whose rules would pass every write, and a
// push to another forge.
func readOnlyRig(t *testing.T, opts ...func(*proxy.Config)) (*forgeRig, *fakeShadow) {
	t.Helper()
	sh := &fakeShadow{}
	g := newForgeRig(t, append([]func(*proxy.Config){func(c *proxy.Config) { c.Shadow = sh.open }}, opts...)...)
	api := withCred(rule("github", "api.github.com", "GET /repos/{repo}/**", "POST /graphql", "POST /repos/{repo}/**"), "github", wire.Inject{Header: "Authorization", Form: "token {secret}"})
	api.GraphQLMutations = []string{"createPullRequest"}
	git := withCred(rule("git", "github.com", "GET|POST /{repo}.git/**"), "github", wire.Inject{BasicUser: "x-access-token"})
	other := rule("gitlab", "gitlab.com", "GET|POST /{repo}.git/**")
	pol := policy(2, api, git, other)
	pol.ReadOnly, pol.Copies = true, []wire.PolicyCopy{{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, PullRequests: "write"}}
	g.portal.set(pol)
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	return g, sh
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

// fakeShadow is a Try's shadow forge in the proxy: it records each call, refuses a label, which it does not
// simulate, and takes the rest, after which the task has made pull request 101.
type fakeShadow struct {
	mu      sync.Mutex
	seeds   []string
	calls   []string
	store   proxy.CopyStore
	version int64
}

// open seeds the fake as shadowforge does: it loads the stored copy from the store it is given.
func (s *fakeShadow) open(ctx context.Context, c domain.Copy, token func(context.Context) (string, error), store proxy.CopyStore) (proxy.Shadow, int64, error) {
	tok, err := token(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seeds = append(s.seeds, string(c.Repo.Path)+" "+tok)
	s.store = store
	saved, _, lerr := store.Load(ctx, 0)
	s.version = saved.Version
	return s, 0, errors.Join(err, lerr)
}

func (s *fakeShadow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
	if strings.HasSuffix(r.URL.Path, "/labels") {
		w.Header().Set("X-Deny-Reason", "shadow_unsimulated")
		http.Error(w, "moor does not simulate POST /repos/example-org/shop-web/labels", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls") {
		v, err := s.store.Save(r.Context(), s.version, domain.CopySaved{Made: domain.ShadowMade{Pulls: []domain.ShadowPull{{Number: 101, Title: "Fix checkout", Head: "fix", Base: "main"}}}})
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		s.version = v
	}
	if strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
		w.WriteHeader(http.StatusCreated)
		writeReportStatus(w, "refs/heads/fix")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, `{"number":101,"title":"Fix checkout","html_url":"https://portal.example.test/tasks/7/shadow/pulls/101"}`)
}

func (s *fakeShadow) seen() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seeds...), append([]string(nil), s.calls...)
}

// copy is the portal's copy route for the task's repository: a GET gives the stored copy when it is above after, and a
// PUT stores the next version when the version sent is the stored one, as the portal does.
func (f *fakePortal) copy(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.copyCalls = append(f.copyCalls, copyCall{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), body})
	if r.Method == http.MethodGet {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if f.stored.Version <= after {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(f.stored)
		return
	}
	var in wire.Copy
	if err := json.Unmarshal(body, &in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if in.Version != f.stored.Version {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(wire.CopyVersion{Version: f.stored.Version})
		return
	}
	in.Version++
	f.stored = in
	_ = json.NewEncoder(w).Encode(wire.CopyVersion{Version: in.Version})
}

// copyCallsMade is each call the proxy made on the copy route, as "METHOD path?query", and the copies it saved.
func (f *fakePortal) copyCallsMade() ([]string, []wire.Copy) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var calls []string
	var puts []wire.Copy
	for _, c := range f.copyCalls {
		q := ""
		if c.query != "" {
			q = "?" + c.query
		}
		calls = append(calls, c.method+" "+c.path+q)
		if c.method == http.MethodPut {
			var in wire.Copy
			_ = json.Unmarshal(c.body, &in)
			puts = append(puts, in)
		}
	}
	return calls, puts
}

func (f *fakePortal) oldRouteCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.oldCalls...)
}

// authorizations is the Authorization header of each request the forge saw.
func (f *forge) authorizations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.auths)
}

func (f *forge) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen
}

// A measured task's writes and reads of its own repository on GitHub go to the shadow forge its proxy seeds with
// the task's read token, with no credential, and the forge sees none of them. The shadow loads the stored copy from the
// portal's copy route at the first request and saves the pull request the task made to it with the version it read; the
// proxy never calls the old shadow route.
func TestATaskATryMeasuresWritesToItsShadowAndTheForgeSeesNothing(t *testing.T) {
	g, sh := readOnlyRig(t)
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
		"POST /github.com/example-org/shop-web.git/git-receive-pack ",
		"GET /github.com/example-org/shop-web.git/info/refs?service=git-upload-pack ",
		"POST /api.github.com/repos/example-org/shop-web/pulls ",
		"POST /api.github.com/graphql ",
		"GET /api.github.com/repos/example-org/shop-web/pulls/101 ",
	}
	seeds, calls := sh.seen()
	if !slices.Equal(calls, want) {
		t.Errorf("the shadow saw\n%q\nwant\n%q", calls, want)
	}
	if !slices.Equal(seeds, []string{"example-org/shop-web " + value}) {
		t.Errorf("the shadow was seeded %q, want once with the task's read token", seeds)
	}
	wantCopyRouteOnly(t, g.portal)
	if n := g.forge.calls(); n != 0 {
		t.Errorf("the forge saw %d requests, want none", n)
	}
	if n := len(g.portal.reports()); n != 0 {
		t.Errorf("%d refusals reported, want none", n)
	}
}

// wantCopyRouteOnly checks the proxy loaded the stored copy at the first request and saved pull request 101 once, with
// the version it read, and never called the old shadow route.
func wantCopyRouteOnly(t *testing.T, f *fakePortal) {
	t.Helper()
	calls, puts := f.copyCallsMade()
	if want := []string{"GET " + shopCopyPath + "?after=0", "PUT " + shopCopyPath}; !slices.Equal(calls, want) {
		t.Errorf("the portal's copy route got %q, want a load at the first request and a save of the new pull request", calls)
	}
	if len(puts) != 1 || puts[0].Version != 0 || len(puts[0].Pulls) != 1 || puts[0].Pulls[0].Number != 101 {
		t.Errorf("the portal was sent %+v, want pull request 101 saved once, with the version read", puts)
	}
	if old := f.oldRouteCalls(); len(old) != 0 {
		t.Errorf("the proxy called the old shadow route %q, want no call", old)
	}
}

// A write the shadow does not simulate is refused with shadow_unsimulated and reported, and so is a push to a forge
// the shadow does not stand in for.
func TestAWriteTheShadowDoesNotSimulateIsRefusedAndReported(t *testing.T) {
	g, _ := readOnlyRig(t)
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
	g, sh := readOnlyRig(t)
	pol := g.portal.policy
	pol.Version, pol.Rules = 3, slices.Clone(pol.Rules)
	pol.Rules[0].Allow = append(pol.Rules[0].Allow, "GET /users/**")
	g.portal.set(pol)
	waitFor(t, "version 3", func() bool { return g.p.Refresh(context.Background()) == nil })
	if code, got := g.sendTo(t, http.MethodGet, "https://api.github.com/users/ana", nil); code == http.StatusForbidden {
		t.Errorf("%d %q, want it to reach the forge", code, got)
	}
	if _, calls := sh.seen(); g.forge.calls() != 1 || len(calls) != 0 {
		t.Errorf("the forge saw %d and the shadow %q, want the forge to take the read", g.forge.calls(), calls)
	}
}

// A normal task's policy, the same rules without read_only, passes the same push to the forge.
func TestARunOfTheSameRulesStillWrites(t *testing.T) {
	g, sh := readOnlyRig(t)
	pol := g.portal.policy
	pol.Version, pol.ReadOnly, pol.Copies = 3, false, nil
	g.portal.set(pol)
	waitFor(t, "version 3", func() bool { return g.p.Refresh(context.Background()) == nil })
	if code, got := g.sendTo(t, http.MethodPost, "https://api.github.com/repos/example-org/shop-web/pulls", []byte("{}")); code != http.StatusCreated {
		t.Errorf("%d %q, want the pull request opened", code, got)
	}
	if _, calls := sh.seen(); len(calls) != 0 || g.forge.calls() != 1 {
		t.Errorf("the shadow saw %q, want the forge to take the Run's write", calls)
	}
}

// writeReportStatus answers a push as git does when it took each of refs, in side-band 1.
func writeReportStatus(w io.Writer, refs ...string) {
	rs := packp.NewReportStatus()
	rs.UnpackStatus = "ok"
	for _, ref := range refs {
		rs.CommandStatuses = append(rs.CommandStatuses, &packp.CommandStatus{ReferenceName: plumbing.ReferenceName(ref), Status: "ok"})
	}
	_ = rs.Encode(sideband.NewMuxer(sideband.Sideband64k, w))
	_, _ = io.WriteString(w, "0000")
}

// A measured task's write the policy refuses gets the real run's refusal, with no Try advice.
func TestAMeasuredWriteThePolicyRefusesCarriesNoTryAdvice(t *testing.T) {
	g, _ := readOnlyRig(t)
	code, got := g.sendTo(t, http.MethodPatch, "https://api.github.com/repos/example-org/shop-web/issues/3", []byte(`{"state":"closed"}`))
	if code != http.StatusForbidden || !strings.HasPrefix(got, "request_not_allowed ") || strings.Contains(got, "do not retry it or work around it") {
		t.Errorf("%d %q, want the real run's 403 with no Try advice", code, got)
	}
}

// What a measured task makes on its shadow links the portal: its pull request the Try's page, and its branch, which
// has no page there, nothing; never github.com.
func TestAMeasuredTasksShadowOutputsLinkThePortalNotTheForge(t *testing.T) {
	g, _ := readOnlyRig(t)
	g.sendTo(t, http.MethodPost, "https://github.com/example-org/shop-web.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix")))
	g.sendTo(t, http.MethodPost, "https://api.github.com/repos/example-org/shop-web/pulls", []byte("{}"))
	want := []wire.OutputReport{{Kind: "pull_request", URL: "https://portal.example.test/tasks/7/shadow/pulls/101", Title: "Fix checkout"}}
	if got := g.settled(t, 1); !slices.Equal(got, want) {
		t.Errorf("outputs %+v, want %+v", got, want)
	}
}

// A Try of a saved task that grants the task's own repository nothing opens no copy for a fetch whose credential is
// withheld: the fetch goes on to GitHub with no credential, as a real run's does, whether the saved task grants another
// repository or none.
func TestATryOfATaskGrantedNothingOnItsRepositoryFetchesAsARealRunDoes(t *testing.T) {
	for name, u := range map[string]*wire.Ungranted{
		"another repository granted": {GrantedOnly: []string{"github"}, Granted: []wire.Repo{{Host: "github.com", Path: "example-org/ui-kit"}}},
		"nothing granted":            {Credentials: []string{"github"}},
	} {
		t.Run(name, func(t *testing.T) {
			sh := &fakeShadow{}
			g := newForgeRig(t, func(c *proxy.Config) { c.Shadow = sh.open })
			git := withCred(rule("git", "github.com", "GET|POST /{repo}.git/**"), "github", wire.Inject{BasicUser: "x-access-token"})
			git.Set = len(u.Credentials) == 0
			pol := policy(2, git)
			pol.ReadOnly, pol.Copies, pol.Ungranted = true, []wire.PolicyCopy{{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, PullRequests: "write"}}, u
			g.portal.set(pol)
			waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
			if code, got := g.sendTo(t, http.MethodGet, "https://github.com/example-org/shop-web.git/info/refs?service=git-upload-pack", nil); code != http.StatusCreated || g.forge.calls() != 1 {
				t.Fatalf("a fetch: %d %q, GitHub saw %d, want GitHub's answer", code, got, g.forge.calls())
			}
			if seeds, calls := sh.seen(); len(seeds)+len(calls) != 0 || len(g.portal.askedFor()) != 0 {
				t.Errorf("the shadow was seeded %q and saw %q after asking for %v, want no copy and no token", seeds, calls, g.portal.askedFor())
			}
		})
	}
}
