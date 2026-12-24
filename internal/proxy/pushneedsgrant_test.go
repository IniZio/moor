package proxy_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/protocol/packp"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

func refusedNoPush(branch string) string {
	return fmt.Sprintf("pushing to %s is not allowed: this task's GitHub access on example-org/shop-web has no push, so add push under permissions.forge for example-org/shop-web", branch)
}

func TestAPushToTheTasksOwnRepositoryGrantedNoPushIsRefusedWithTheGrantNamed(t *testing.T) {
	g, up := pushGrantedRig(t, func(p *wire.Policy) { p.NoOwnPush = true })
	host := localhost(up.srv)
	if resp, body := do(t, g.client, "GET", "http://"+host+"/example-org/shop-web.git/info/refs?service=git-receive-pack", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the ref advertisement before the push: %s %s", resp.Status, body)
	}
	for _, c := range []struct {
		name, branch string
		cmd          *packp.Command
	}{
		{"a new branch", "cases", create("refs/heads/cases")},
		{"a force push", "fix", update("refs/heads/fix")},
	} {
		resp, body := g.pushTo(t, host, "example-org/shop-web", receivePack(t, gitCaps, c.cmd))
		if got := statuses(t, []byte(body), true)[c.cmd.Name.String()]; resp.Header.Get("X-Deny-Reason") != "push_not_allowed" || got != refusedNoPush(c.branch) {
			t.Errorf("%s: %s %q %q, want push_not_allowed and %q", c.name, resp.Status, resp.Header.Get("X-Deny-Reason"), got, refusedNoPush(c.branch))
		}
	}
	if got := up.requests(); len(got) != 1 {
		t.Errorf("the server saw %q, want only the ref advertisement", got)
	}
	waitFor(t, "both refusals reported", func() bool {
		details := pushNotAllowedDetails(g.portal.reports())
		return slices.Contains(details, refusedNoPush("cases")) && slices.Contains(details, refusedNoPush("fix"))
	})
}

// pushNotAllowedDetails is the detail of each report that gave push_not_allowed as its reason.
func pushNotAllowedDetails(reports []wire.BlockedReport) []string {
	var details []string
	for _, b := range reports {
		if b.Reason == "push_not_allowed" {
			details = append(details, b.Detail)
		}
	}
	return details
}

func TestAPushToARepositoryGrantedPushPassesWhenTheOwnRepositoryHasNone(t *testing.T) {
	g, up := pushGrantedRig(t, func(p *wire.Policy) { p.NoOwnPush = true })
	if resp, body := g.pushTo(t, localhost(up.srv), "oursky/os-agent", receivePack(t, gitCaps, create("refs/heads/cases"))); resp.StatusCode != http.StatusOK {
		t.Fatalf("a push to os-agent: %s %s", resp.Status, body)
	}
}

func TestAPolicyWithoutTheNoPushMarkLetsTheOwnPushGoAsBefore(t *testing.T) {
	g, up := pushGrantedRig(t, nil)
	if resp, body := g.pushTo(t, localhost(up.srv), "example-org/shop-web", receivePack(t, gitCaps, create("refs/heads/cases"))); resp.StatusCode != http.StatusOK {
		t.Fatalf("a push to the own repository: %s %s", resp.Status, body)
	}
}

// A Try of a saved task whose own grant has no push refuses the push as a run does, and the shadow sees none of it.
func TestATryOfATaskGrantedNoPushRefusesThePushBeforeTheShadow(t *testing.T) {
	sh := &fakeShadow{}
	g := newForgeRig(t, func(c *proxy.Config) { c.Shadow = sh.open })
	pol := policy(2, withCred(rule("git", "github.com", "GET|POST /{repo}.git/**"), "github", wire.Inject{BasicUser: "x-access-token"}))
	pol.ReadOnly, pol.Copies, pol.NoOwnPush = true, []wire.PolicyCopy{{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, PullRequests: "write"}}, true
	g.portal.set(pol)
	waitFor(t, "version 2", func() bool { return g.p.Refresh(context.Background()) == nil })
	_, got := g.sendTo(t, http.MethodPost, "https://github.com/example-org/shop-web.git/git-receive-pack", receivePack(t, gitCaps, create("refs/heads/fix")))
	if !strings.HasPrefix(got, "push_not_allowed ") || !strings.Contains(got, refusedNoPush("fix")) {
		t.Errorf("a push: %q, want push_not_allowed and %q", got, refusedNoPush("fix"))
	}
	if _, calls := sh.seen(); len(calls) != 0 {
		t.Errorf("the shadow saw %q, want none", calls)
	}
}
