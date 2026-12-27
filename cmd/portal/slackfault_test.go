package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// secretChan is a private channel the bot is in.
const secretChan = "G0SECRET"

// privateScopeWords is what Settings says when the Slack app lacks groups:read.
const privateScopeWords = "Slack mentions are not read: the Slack app lacks the groups:read scope, so someone must add it and reinstall the Slack app"

// A rig whose Slack app lacks groups:read, with a private channel the bot is in.
func privateFaultRig(t *testing.T) (*slackRig, *slackReplica) {
	t.Helper()
	scopes := slices.DeleteFunc(slices.Clone(slacktest.DefaultScopes), func(s string) bool { return s == "groups:read" })
	r := newSlackRig(t, slacktest.WithScopes(scopes...))
	r.fake.AddChannel(slacktest.Channel{ID: secretChan, Name: "secret", Private: true})
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	return r, p
}

func slackRow(t *testing.T, p *slackReplica) string {
	t.Helper()
	got, _, err := p.db.SurfaceLink(context.Background(), "slack")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// The slack-app row is read from the database by every replica, so a replica that connects must not hide the reason
// another replica still fails with.
func TestAReplicaThatConnectsDoesNotHideWhyAnotherOneStillFails(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	failing := r.replica(nil)
	failing.front.sock.Token = func(context.Context) (string, error) { return "", domain.ErrNotFound }
	again, tried := make(chan struct{}), make(chan struct{}, 4)
	failing.front.wait = func(ctx context.Context, _ time.Duration) bool {
		tried <- struct{}{}
		select {
		case <-again:
			return true
		case <-ctx.Done():
			return false
		}
	}
	failing.linked(t)
	select {
	case <-tried:
	case <-time.After(5 * time.Second):
		t.Fatal("the failing replica never kept its reason")
	}
	want := slackRow(t, failing)
	if !strings.Contains(want, "no app-level token") {
		t.Fatalf("the failing replica kept %q, want why it has no token", want)
	}
	greeting := r.replica(nil)
	greeting.linked(t)
	if got := waitLink(t, greeting.db, func(s string) bool { return s == "" }); got != "" {
		t.Fatalf("the row says %q after the other replica connected, want nothing", got)
	}
	again <- struct{}{}
	select {
	case <-tried:
	case <-time.After(5 * time.Second):
		t.Fatal("the failing replica did not try again")
	}
	if got := slackRow(t, failing); got != want {
		t.Errorf("the row says %q while a replica still fails, want %q", got, want)
	}
}

// A mention in a public channel reads, and says nothing of the private channel whose mention the Slack app cannot read.
func TestAMentionReadInAPublicChannelLeavesAPrivateChannelsScopeFaultStanding(t *testing.T) {
	t.Parallel()
	r, p := privateFaultRig(t)
	r.mention(slacktest.Mention{Channel: secretChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	if got := slackRow(t, p); got != privateScopeWords {
		t.Fatalf("the slack-app row says %q, want %q", got, privateScopeWords)
	}
	public := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(2)
	p.pass()
	if out := p.outcome(t, public.EventID); !strings.HasPrefix(out, "started task ") {
		t.Fatalf("outcome %q, want the public mention read", out)
	}
	if got := slackRow(t, p); got != privateScopeWords {
		t.Errorf("the slack-app row says %q after a public mention read, want the private fault still %q", got, privateScopeWords)
	}
}

// The fault goes once the lookup that lacked the scope succeeds.
func TestAScopeFaultClearsWhenThePrivateLookupSucceeds(t *testing.T) {
	t.Parallel()
	r, p := privateFaultRig(t)
	sent := r.mention(slacktest.Mention{Channel: secretChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	if got := slackRow(t, p); got != privateScopeWords {
		t.Fatalf("the slack-app row says %q, want %q", got, privateScopeWords)
	}
	r.fake.SetScopes(slacktest.DefaultScopes...)
	p.pass()
	if got := slackRow(t, p); got != "" {
		t.Errorf("the slack-app row says %q once the private mention reads, want nothing", got)
	}
	if out := p.outcome(t, sent.EventID); out == "" {
		t.Error("the private mention is still unread, want it read once the scope was back")
	}
}
