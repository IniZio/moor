package main

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// The eyes need reactions:write. The Slack app that lacks it is told where a person looks, not only in a log.
func TestEyesThatNeedAScopeTheSlackAppLacksAreToldOnTheSlackAppRow(t *testing.T) {
	t.Parallel()
	scopes := slices.DeleteFunc(slices.Clone(slacktest.DefaultScopes), func(s string) bool { return s == "reactions:write" })
	r := newSlackRig(t, slacktest.WithScopes(scopes...))
	p := r.replica(nil)
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	h := heardHands{at: surfaces{slack: r.slackReplier(nil)}, show: func(ctx context.Context, fn func(context.Context)) { fn(ctx) }, links: p.db}
	h.Saw(context.Background(), "t1", domain.MessageData{Origin: &domain.Origin{Surface: domain.SurfaceSlack, Ref: shopChan + "/" + sent.TS + "/" + sent.TS}})
	want := "Slack eyes are not put on mentions: the Slack app lacks the reactions:write scope, so someone must add it and reinstall the Slack app"
	if got := slackRow(t, p); got != want {
		t.Errorf("the slack-app row says %q, want %q", got, want)
	}
}
