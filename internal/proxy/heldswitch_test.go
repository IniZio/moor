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

// heldRig is a proxy rig that a test serves held Box policies through.
type heldRig struct {
	*rig
	t  *testing.T
	up string
}

// serve has the portal serve pol, which allows GET path alone, and the proxy read it.
func (h heldRig) serve(pol wire.Policy) {
	h.t.Helper()
	h.portal.set(pol)
	if err := h.p.Refresh(context.Background()); err != nil {
		h.t.Fatal(err)
	}
}

// passes tells whether GET path passes the proxy, and what the upstream saw.
func (h heldRig) passes(path string) (bool, string) {
	resp, body := do(h.t, h.client, "GET", "https://"+h.up+path, nil)
	return resp.StatusCode == http.StatusOK, body
}

// heldPolicy is the policy a held Box b is served at its step i at version 1.
func (h heldRig) heldPolicy(i int, b domain.Box, works bool) wire.Policy {
	return h.heldPolicyAt(i, 1, b, works)
}

// heldPolicyAt is b's policy at step i, at version as the portal serves it: GET /step-i, with the credential if works.
func (h heldRig) heldPolicyAt(i, version int, b domain.Box, works bool) wire.Policy {
	r := rule("s", h.up, "GET /step-"+strconv.Itoa(i))
	if works {
		r = withCred(r, "github", bearerSecret)
	}
	pol := policy(b.HeldVersion(version, works), r)
	pol.SpecVersion = b.HeldVersion(3, works)
	return pol
}

// A held Box's proxy is served the narrow policy, then a task's, then the narrow one again as the task ends and gives
// the Box back. Each must take effect at once.
func TestAHeldBoxsProxyKeepsEachPolicyThePortalServesAsItsBoxIsTakenAndGivenBack(t *testing.T) {
	g := newRig(t, wire.Policy{})
	h := heldRig{rig: g, t: t, up: hostPort(g.tlsUp)}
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
	for i, s := range steps {
		h.serve(h.heldPolicy(i, s.b, s.works))
		ok, body := h.passes("/step-" + strconv.Itoa(i))
		if !ok || s.works != strings.Contains(body, value) {
			t.Errorf("%s: its own policy is not the one the proxy enforces (credential %v): %s", s.name, s.works, body)
		}
		if ok, _ := h.passes("/step-" + strconv.Itoa(i-1)); i > 0 && ok {
			t.Errorf("%s: the policy before it still holds", s.name)
		}
	}
}

// As on the live service, the Box's own policy is at a lower version than its task's, which a settings save moves
// on, and the next task, of another repository, is at a lower version than the one before.
func TestAHeldBoxsProxyKeepsEachPolicyWhenItsTasksVersionsDifferFromTheBoxsOwn(t *testing.T) {
	g := newRig(t, wire.Policy{})
	h := heldRig{rig: g, t: t, up: hostPort(g.tlsUp)}
	steps := []struct {
		name    string
		version int
		b       domain.Box
		works   bool
	}{
		{"free", 41, domain.Box{Holds: 0}, false},
		{"taken", 53, domain.Box{Holds: 1, Task: "41"}, true},
		{"settings saved", 54, domain.Box{Holds: 1, Task: "41"}, true},
		{"ended", 42, domain.Box{Holds: 1, Task: "41"}, false},
		{"given back", 42, domain.Box{Holds: 2}, false},
		{"taken by another repository's task", 50, domain.Box{Holds: 3, Task: "52"}, true},
	}
	var served []wire.Policy
	for i, s := range steps {
		served = append(served, h.heldPolicyAt(i, s.version, s.b, s.works))
		h.serve(served[i])
		ok, body := h.passes("/step-" + strconv.Itoa(i))
		if !ok || s.works != strings.Contains(body, value) {
			t.Fatalf("%s: its own policy is not the one the proxy enforces (credential %v): %s", s.name, s.works, body)
		}
	}
	h.serve(served[1])
	if ok, _ := h.passes("/step-1"); ok {
		t.Errorf("a policy from before the last hand-over replaced the next task's")
	}
}

// While a task works in a held Box, an older portal copy serves the Box's narrow policy at spec version 0. The proxy
// keeps the task's.
func TestAHeldBoxsProxyKeepsItsTasksPolicyOverAnOlderPortalCopysNarrowOne(t *testing.T) {
	g := newRig(t, wire.Policy{})
	h := heldRig{rig: g, t: t, up: hostPort(g.tlsUp)}
	h.serve(h.heldPolicy(1, domain.Box{Holds: 1, Task: "41"}, true))
	h.serve(policy(1, rule("old", h.up, "GET /old")))
	if ok, _ := h.passes("/old"); ok {
		t.Errorf("an older portal copy's narrow policy replaced the task's")
	}
	if ok, body := h.passes("/step-1"); !ok || !strings.Contains(body, value) {
		t.Errorf("an older portal copy's policy dropped the task's: %s", body)
	}
}

// A credential read while a task works in a held Box is not served once the task ended, even under a policy that
// still names it: the proxy asks the portal again, which refuses.
func TestAHeldBoxsProxyServesNoCachedCredentialOnceItsTaskEnded(t *testing.T) {
	g := newRig(t, wire.Policy{})
	up := hostPort(g.tlsUp)
	b := domain.Box{Holds: 1, Task: "41"}
	pol := policy(1, withCred(rule("github", up, "GET /**"), "github", bearerSecret))
	pol.SpecVersion = b.HeldVersion(3, true)
	g.portal.set(pol)
	if err := g.p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil); resp.StatusCode != http.StatusOK || !strings.Contains(body, value) {
		t.Fatalf("while the task works: %s: %s", resp.Status, body)
	}
	pol.SpecVersion = b.HeldVersion(3, false)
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
