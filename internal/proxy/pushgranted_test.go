package proxy_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// tokenServer is a git server that answers every request and records the token and the path of each.
type tokenServer struct {
	mu   sync.Mutex
	seen []string
	srv  *httptest.Server
}

func newTokenServer(t *testing.T) *tokenServer {
	t.Helper()
	s := &tokenServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, tok, _ := r.BasicAuth()
		s.mu.Lock()
		s.seen = append(s.seen, r.Method+" "+r.URL.Path+" "+tok)
		s.mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *tokenServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

// pushGrantedRig is a task on shop-web (default main) granted push on oursky/os-agent (default trunk), read on ui-kit.
func pushGrantedRig(t *testing.T, edit func(*wire.Policy)) (*rig, *tokenServer) {
	t.Helper()
	up := newTokenServer(t)
	g := newRig(t, wire.Policy{})
	pol := readPolicy(1, localhost(up.srv), "oursky/os-agent", "example-org/ui-kit")
	pol.DefaultBranch = "main"
	pol.ProtectedBranches = []string{"release/*"}
	pol.Pushes = []wire.PushTarget{{Host: "github.com", Path: "oursky/os-agent", DefaultBranch: "trunk"}}
	if edit != nil {
		edit(&pol)
	}
	g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	return g, up
}

func (g *rig) pushTo(t *testing.T, host, repo string, body []byte) (*http.Response, string) {
	t.Helper()
	resp, err := g.client.Post("http://"+host+"/"+repo+".git/git-receive-pack", "application/x-git-receive-pack-request", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestAPushToARepositoryGrantedPushPassesWithItsOwnToken(t *testing.T) {
	g, up := pushGrantedRig(t, nil)
	host := localhost(up.srv)
	if resp, body := do(t, g.client, "GET", "http://"+host+"/oursky/os-agent.git/info/refs?service=git-receive-pack", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the ref advertisement for the push: %s %s", resp.Status, body)
	}
	if resp, body := g.pushTo(t, host, "oursky/os-agent", receivePack(t, gitCaps, create("refs/heads/cases"))); resp.StatusCode != http.StatusOK {
		t.Fatalf("a push of a new branch: %s %s", resp.Status, body)
	}
	want := []string{
		"GET /oursky/os-agent.git/info/refs read-oursky/os-agent",
		"POST /oursky/os-agent.git/git-receive-pack read-oursky/os-agent",
	}
	if got := up.requests(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the server saw\n%q\nwant\n%q", got, want)
	}
}

func TestAPushToARepositoryGrantedPushIsGuardedByItsOwnDefaultBranch(t *testing.T) {
	g, up := pushGrantedRig(t, nil)
	host := localhost(up.srv)
	for _, c := range []struct {
		name, ref, reason, status string
		remove                    bool
	}{
		{name: "its default branch", ref: "refs/heads/trunk", reason: "push_not_allowed", status: refusedDefault},
		{name: "a tag", ref: "refs/tags/v1", reason: "push_not_allowed", status: refusedTag},
		{name: "a delete", ref: "refs/heads/old", reason: "push_not_allowed", status: refusedDelete, remove: true},
		{name: "a protected branch", ref: "refs/heads/release/1", reason: "branch_protected", status: refusedProtected("release/1", "release/*")},
	} {
		cmd := create(c.ref)
		if c.remove {
			cmd = remove(c.ref)
		}
		resp, body := g.pushTo(t, host, "oursky/os-agent", receivePack(t, gitCaps, cmd))
		if got := statuses(t, []byte(body), true)[c.ref]; resp.Header.Get("X-Deny-Reason") != c.reason || got != c.status {
			t.Errorf("%s: %s %q %q, want %s and %q", c.name, resp.Status, resp.Header.Get("X-Deny-Reason"), got, c.reason, c.status)
		}
	}
	if resp, body := g.pushTo(t, host, "oursky/os-agent", receivePack(t, gitCaps, create("refs/heads/main"))); resp.StatusCode != http.StatusOK {
		t.Errorf("main, the task's own default branch and not os-agent's: %s %s, want it to pass", resp.Status, body)
	}
	if resp, _ := g.pushTo(t, host, "example-org/shop-web", receivePack(t, gitCaps, create("refs/heads/trunk"))); resp.StatusCode != http.StatusOK {
		t.Errorf("trunk on the task's own repository: %s, want it to pass", resp.Status)
	}
	if got := up.requests(); len(got) != 2 {
		t.Errorf("the server saw %q, want only the two pushes that pass", got)
	}
}

func TestAPushToARepositoryGrantedPushWithItsDefaultBranchUnknownRefusesMainAndMaster(t *testing.T) {
	g, up := pushGrantedRig(t, func(p *wire.Policy) { p.Pushes[0].DefaultBranch = "" })
	for _, ref := range []string{"refs/heads/main", "refs/heads/Master"} {
		resp, body := g.pushTo(t, localhost(up.srv), "oursky/os-agent", receivePack(t, gitCaps, create(ref)))
		if got := statuses(t, []byte(body), true)[ref]; got != refusedDefault+": the default branch could not be read, so main and master are refused" {
			t.Errorf("%s: %s %q, want it refused", ref, resp.Status, got)
		}
	}
	if got := up.requests(); len(got) != 0 {
		t.Errorf("the server saw %q, want nothing", got)
	}
}

func TestAPushToARepositoryGrantedOnlyReadIsStillNotAllowed(t *testing.T) {
	g, up := pushGrantedRig(t, nil)
	resp, body := g.pushTo(t, localhost(up.srv), "example-org/ui-kit", receivePack(t, gitCaps, create("refs/heads/cases")))
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "request_not_allowed" {
		t.Errorf("a push to ui-kit: %s %s, want 403 request_not_allowed", resp.Status, body)
	}
	if got := up.requests(); len(got) != 0 {
		t.Errorf("the server saw %q, want nothing", got)
	}
}

func TestATryRefusesAPushToARepositoryGrantedPushAndTheForgeSeesNothing(t *testing.T) {
	g, sh := readOnlyRig(t)
	pol := g.portal.policy
	pol.Version, pol.Rules = 3, slices.Clone(pol.Rules)
	pol.Rules[1].Allow = append(pol.Rules[1].Allow, "GET /{allowed}.git/info/refs", "POST /{allowed}.git/git-upload-pack")
	pol.Allowed = []wire.Repo{{Host: "github.com", Path: "example-org/shop-web"}, {Host: "github.com", Path: "oursky/os-agent"}}
	pol.Pushes = []wire.PushTarget{{Host: "github.com", Path: "oursky/os-agent", DefaultBranch: "main"}}
	g.portal.set(pol)
	waitFor(t, "version 3", func() bool { return g.p.Refresh(context.Background()) == nil })
	code, got := g.sendTo(t, http.MethodPost, "https://github.com/oursky/os-agent.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/cases")))
	if code != http.StatusForbidden || !strings.HasPrefix(got, "shadow_unsimulated ") {
		t.Errorf("%d %q, want a 403 saying the Try does not simulate it", code, got)
	}
	if _, calls := sh.seen(); g.forge.calls() != 0 || len(calls) != 0 {
		t.Errorf("the forge saw %d requests and the shadow %q, want neither to see the push", g.forge.calls(), calls)
	}
}
