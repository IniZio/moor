package proxy_test

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/protocol/packp"

	"github.com/IniZio/moor/internal/wire"
)

// refusedProtected is the status git prints beside a ref that a protected_branches pattern refused.
func refusedProtected(branch, pattern string) string {
	return "pushing to " + branch + " is not allowed from a task: it matches \"" + pattern + "\" in protected_branches of the settings"
}

func protectedRig(t *testing.T, patterns ...string) (*rig, *gitServer) {
	t.Helper()
	up := newGitServer(t)
	g := newRig(t, wire.Policy{})
	pol := policy(1, rule("git", localhost(up.srv), "GET /**", "POST /**"))
	pol.DefaultBranch, pol.ProtectedBranches = "trunk", patterns
	g.portal.set(pol)
	waitFor(t, "version 1", func() bool { return g.p.Refresh(context.Background()) == nil })
	return g, up
}

func TestAPushToAProtectedBranchIsRefusedNamingTheBranchAndThePattern(t *testing.T) {
	g, up := protectedRig(t, "production", "release/**", "hotfix-*")
	cases := []struct{ ref, pattern string }{
		{"refs/heads/production", "production"},
		{"refs/heads/Production", "production"},
		{"refs/heads/release/1.0", "release/**"},
		{"refs/heads/release/1.0/rc1", "release/**"},
		{"refs/heads/hotfix-42", "hotfix-*"},
	}
	for _, c := range cases {
		for name, cmd := range map[string]*packp.Command{"update": update(c.ref), "create": create(c.ref)} {
			before, _ := up.got()
			resp, got := g.push(t, up, bytes.NewReader(receivePack(t, gitCaps, cmd)), http.Header{})
			after, _ := up.got()
			branch := c.ref[len("refs/heads/"):]
			if s := statuses(t, got, true)[c.ref]; s != refusedProtected(branch, c.pattern) || len(after) != len(before) || resp.Header.Get("X-Deny-Reason") != "branch_protected" {
				t.Errorf("%s of %s: status %q, reason %q, %d reached the upstream", name, c.ref, s, resp.Header.Get("X-Deny-Reason"), len(after)-len(before))
			}
		}
	}
}

func TestABranchBesideTheProtectedOnesPasses(t *testing.T) {
	g, up := protectedRig(t, "production", "release/**", "hotfix-*")
	for _, ref := range []string{"refs/heads/fix-checkout", "refs/heads/production-notes", "refs/heads/releases/1", "refs/heads/feature/hotfix-1"} {
		if resp, got := g.push(t, up, bytes.NewReader(receivePack(t, gitCaps, update(ref))), http.Header{}); string(got) != "pushed" {
			t.Errorf("%s: %s %q", ref, resp.Status, got)
		}
	}
}

func TestAProtectedBranchIsReportedWithAReasonOfItsOwnAndNoAllowEntry(t *testing.T) {
	g, up := protectedRig(t, "release/**")
	g.push(t, up, bytes.NewReader(receivePack(t, gitCaps, update("refs/heads/release/2"), create("refs/tags/v1"))), http.Header{})
	waitFor(t, "two reports", func() bool { return len(g.portal.reports()) == 2 })
	reasons := map[string]string{}
	for _, r := range g.portal.reports() {
		if r.Entry != "" || r.Rule != "git" || r.Method != "POST" || r.Path != "/example-org/shop-web.git/git-receive-pack" {
			t.Errorf("report %+v", r)
		}
		reasons[r.Reason] = r.Detail
	}
	if reasons["branch_protected"] != refusedProtected("release/2", "release/**") || reasons["push_not_allowed"] != refusedTag {
		t.Errorf("reasons %v", reasons)
	}
}

func TestAProtectedBranchPushWithoutReportStatusIsRefusedWith403(t *testing.T) {
	g, up := protectedRig(t, "release/**")
	resp, body := g.push(t, up, bytes.NewReader(receivePack(t, nil, update("refs/heads/release/2"))), http.Header{})
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("X-Deny-Reason") != "branch_protected" || !bytes.Contains(body, []byte(refusedProtected("release/2", "release/**"))) {
		t.Fatalf("%s %q: %s", resp.Status, resp.Header.Get("X-Deny-Reason"), body)
	}
	if bytes.Contains(body, []byte("A person may allow it")) {
		t.Errorf("the 403 offers an allow: %s", body)
	}
}

func TestAnEmptyListProtectsTheDefaultBranchAlone(t *testing.T) {
	g, up := protectedRig(t)
	if resp, got := g.push(t, up, bytes.NewReader(receivePack(t, gitCaps, update("refs/heads/release/1"))), http.Header{}); string(got) != "pushed" {
		t.Errorf("%s %q", resp.Status, got)
	}
	_, got := g.push(t, up, bytes.NewReader(receivePack(t, gitCaps, update("refs/heads/trunk"))), http.Header{})
	if s := statuses(t, got, true)["refs/heads/trunk"]; s != refusedDefault {
		t.Errorf("the default branch: %q", s)
	}
}

func TestADefaultBranchOnTheListIsRefusedAsTheDefaultBranch(t *testing.T) {
	g, up := protectedRig(t, "trunk")
	_, got := g.push(t, up, bytes.NewReader(receivePack(t, gitCaps, update("refs/heads/trunk"))), http.Header{})
	if s := statuses(t, got, true)["refs/heads/trunk"]; s != refusedDefault {
		t.Errorf("%q", s)
	}
}

func TestAControlCharacterInAMatchedBranchNeverReachesTheReport(t *testing.T) {
	g, up := protectedRig(t, "release/**")
	_, got := g.push(t, up, bytes.NewReader(receivePack(t, gitCaps, update("refs/heads/release/a\x01b"))), http.Header{})
	if s := statuses(t, got, true)["refs/heads/release/a\x01b"]; s != refusedProtected("release/a?b", "release/**") {
		t.Errorf("%q", s)
	}
}
