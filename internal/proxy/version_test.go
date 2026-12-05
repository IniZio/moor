package proxy_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// A read that began before a newer one can land after it. The proxy keeps enforcing the newer policy.
func TestAnOlderPolicyReadNeverReplacesANewerOne(t *testing.T) {
	g := newRig(t, wire.Policy{})
	up := hostPort(g.tlsUp)
	g.portal.set(policy(2, rule("staging", up, "GET /**")))
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	g.portal.set(policy(1))
	if err := g.p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("after an older read: %s: %s", resp.Status, body)
	}
}

// Applying a task's spec keeps the settings version, so a read of the older spec that lands after the newer one
// must not put it back.
func TestAnOlderSpecReadNeverReplacesANewerOneUnderTheSamePolicyVersion(t *testing.T) {
	g := newRig(t, wire.Policy{})
	up := hostPort(g.tlsUp)
	pol := policy(1, withCred(rule("github", up, "GET /**"), "github", wire.Inject{Header: "Authorization", Form: "Bearer {secret}"}))
	pol.SpecVersion = 2
	g.portal.set(pol)
	waitFor(t, "spec version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	if resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s", resp.Status, body)
	}
	pol.SpecVersion = 1
	g.portal.set(pol)
	if err := g.p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s", resp.Status, body)
	}
	if n := len(g.portal.askedFor()); n != 1 {
		t.Errorf("after an older spec read the proxy read the value %d times, want once under spec version 2", n)
	}
}
