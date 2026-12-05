package proxy_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// An Apply that narrows the task's grants on its own repository keeps the settings version, so the token minted
// before it must not serve the next request.
func TestAnAppliedSpecVersionMintsTheTokenAgainUnderTheSamePolicyVersion(t *testing.T) {
	g := newRig(t, wire.Policy{})
	up := hostPort(g.tlsUp)
	pol := policy(1, withCred(rule("github", up, "GET /**"), "github", wire.Inject{Header: "Authorization", Form: "Bearer {secret}"}))
	pol.SpecVersion = 1
	g.portal.set(pol)
	waitFor(t, "spec version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	for range 2 {
		if resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s", resp.Status, body)
		}
	}
	if n := len(g.portal.askedFor()); n != 1 {
		t.Fatalf("the proxy read the value %d times under one spec version, want once", n)
	}
	pol.SpecVersion = 2
	g.portal.set(pol)
	if err := g.p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resp, body := do(t, g.client, "GET", "https://"+up+"/x", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s", resp.Status, body)
	}
	if n := len(g.portal.askedFor()); n != 2 {
		t.Errorf("after the spec moved to v2 the proxy read the value %d times in all, want a second read", n)
	}
}
