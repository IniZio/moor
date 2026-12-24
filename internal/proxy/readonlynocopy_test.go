package proxy_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// A policy that says read_only and lists no copy is a measured task with no copy: a push to its own repository on GitHub is
// refused as one no copy simulates and reaches neither GitHub nor a copy, and a fetch passes to GitHub as any task's does.
func TestReadOnlyWithNoListIsAMeasuredTaskWithNoCopy(t *testing.T) {
	pol := copiesPolicy()
	pol.Copies, pol.ReadOnly = nil, true
	copies := &fakeCopies{}
	g := copiesRig(t, pol, copies)
	code, got := g.sendTo(t, http.MethodPost, "https://github.com/example-org/shop-web.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix")))
	if code != http.StatusForbidden || !strings.HasPrefix(got, "shadow_unsimulated ") {
		t.Errorf("a push to the own repository: %d %q, want shadow_unsimulated", code, got)
	}
	if n := g.forge.calls(); n != 0 {
		t.Errorf("GitHub saw %d requests of the push, want none", n)
	}
	if code, got = g.sendTo(t, http.MethodGet, "https://github.com/example-org/shop-web.git/info/refs?service=git-upload-pack", nil); code == http.StatusForbidden {
		t.Errorf("a fetch: %d %q, want it to pass", code, got)
	}
	if n := g.forge.calls(); n != 1 {
		t.Errorf("GitHub saw %d requests, want the fetch alone", n)
	}
	if opens, calls := copies.seen(); !slices.Equal(opens, nil) || !slices.Equal(calls, nil) {
		t.Errorf("the copies opened %q and saw %q, want nothing", opens, calls)
	}
}
