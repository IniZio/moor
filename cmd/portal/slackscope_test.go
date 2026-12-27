package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

// A Slack app installed without channels:read cannot tell a mention's channel, so every mention fails to read. The
// slack-app row of Settings says which scope is missing and that the Slack app needs reinstalling, and clears once a
// mention reads again.
func TestAMentionTheAppCannotReadForWantOfAScopeIsToldOnTheSlackAppRowUntilItReads(t *testing.T) {
	t.Parallel()
	var scopes []string
	for _, s := range slacktest.DefaultScopes {
		if s != "channels:read" {
			scopes = append(scopes, s)
		}
	}
	r := newSlackRig(t, slacktest.WithScopes(scopes...))
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	reason := func() string {
		got, _, err := p.db.SurfaceLink(context.Background(), "slack")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	want := "Slack mentions are not read: the Slack app lacks the channels:read scope, so someone must add it and reinstall the Slack app"
	if got := reason(); got != want {
		t.Fatalf("the slack-app row says %q, want %q", got, want)
	}
	if out := p.outcome(t, sent.EventID); out == "" || strings.Contains(out, "started task") {
		t.Errorf("outcome %q, want the mention kept unread", out)
	}
	r.fake.SetScopes(slacktest.DefaultScopes...)
	p.pass()
	if got := reason(); got != "" {
		t.Errorf("the slack-app row says %q once the mention reads, want nothing", got)
	}
	if out := p.outcome(t, sent.EventID); !strings.HasPrefix(out, "started task ") {
		t.Errorf("outcome %q, want the mention started a task once the scope was back", out)
	}
}
