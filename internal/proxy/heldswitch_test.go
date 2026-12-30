package proxy_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var bearerSecret = wire.Inject{Header: "Authorization", Form: "Bearer {secret}"}

// A held Box's proxy is served the narrow policy, then a task's, then the narrow one again as the task ends and gives
// the Box back. Each must take effect at once, and a policy an older portal copy serves at spec version 0 must not.
func TestAHeldBoxsProxyKeepsEachPolicyThePortalServesAsItsBoxIsTakenAndGivenBack(t *testing.T) {
	g := newRig(t, wire.Policy{})
	up := hostPort(g.tlsUp)
	steps := []struct {
		name  string
		b     domain.Box
		works bool
	}{
		{"free", domain.Box{Holds: 0}, false},
		{"taken", domain.Box{Holds: 1, Task: "41"}, true},
		{"ended", domain.Box{Holds: 1, Task: "41"}, false},
		{"given back", domain.Box{Holds: 2}, false},
		{"taken again", domain.Box{Holds: 3, Task: "52"}, true},
	}
	passes := func(path string) (bool, string) {
		resp, body := do(t, g.client, "GET", "https://"+up+path, nil)
		return resp.StatusCode == http.StatusOK, body
	}
	for i, s := range steps {
		path := "/step-" + strconv.Itoa(i)
		r := rule("s", up, "GET "+path)
		if s.works {
			r = withCred(r, "github", bearerSecret)
		}
		pol := policy(1, r)
		pol.SpecVersion = s.b.HeldSpecVersion(3, s.works)
		g.portal.set(pol)
		if err := g.p.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		ok, body := passes(path)
		if !ok {
			t.Fatalf("%s: its own policy is not the one the proxy enforces: %s", s.name, body)
		}
		if s.works != strings.Contains(body, value) {
			t.Errorf("%s: the credential is added %v, want %v: %s", s.name, !s.works, s.works, body)
		}
		if i > 0 {
			if ok, _ := passes("/step-" + strconv.Itoa(i-1)); ok {
				t.Errorf("%s: the policy before it still holds", s.name)
			}
		}
		if s.works {
			old := policy(1, rule("old", up, "GET /old"))
			g.portal.set(old)
			if err := g.p.Refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			if ok, _ := passes("/old"); ok {
				t.Errorf("%s: an older portal copy's narrow policy replaced the task's", s.name)
			}
			if ok, _ := passes(path); !ok {
				t.Errorf("%s: an older portal copy's policy dropped the task's", s.name)
			}
		}
	}
}

// A credential read while a task works in a held Box is not served once the task ended, even under a policy that
// still names it: the proxy asks the portal again, which refuses.
func TestAHeldBoxsProxyServesNoCachedCredentialOnceItsTaskEnded(t *testing.T) {
	g := newRig(t, wire.Policy{})
	up := hostPort(g.tlsUp)
	b := domain.Box{Holds: 1, Task: "41"}
	pol := policy(1, withCred(rule("github", up, "GET /**"), "github", bearerSecret))
	pol.SpecVersion = b.HeldSpecVersion(3, true)
	g.portal.set(pol)
	if err := g.p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil); resp.StatusCode != http.StatusOK || !strings.Contains(body, value) {
		t.Fatalf("while the task works: %s: %s", resp.Status, body)
	}
	pol.SpecVersion = b.HeldSpecVersion(3, false)
	g.portal.mu.Lock()
	g.portal.policy, g.portal.refuse = pol, "the Box's task has ended"
	g.portal.mu.Unlock()
	if err := g.p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil)
	if strings.Contains(body, value) {
		t.Errorf("the ended task's cached credential was served: %s: %s", resp.Status, body)
	}
	if n := len(g.portal.askedFor()); n != 2 {
		t.Errorf("the proxy read the value %d times, want again after the task ended", n)
	}
}
