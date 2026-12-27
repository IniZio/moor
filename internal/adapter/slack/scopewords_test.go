package slack_test

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// A Slack app that lacks every scope conversations.info takes, asked about a channel the bot cannot find, is told the
// scopes as a list a person reads, not as "a or b or c or d".
func TestAMentionLackingSeveralScopesListsThemAsASentence(t *testing.T) {
	t.Parallel()
	scopes := slices.DeleteFunc(slices.Clone(slacktest.DefaultScopes), func(s string) bool { return s == "channels:read" || s == "groups:read" })
	f := slacktest.NewForTest(t, slacktest.WithScopes(scopes...))
	f.AddChannel(slacktest.Channel{ID: "G0LOCKED", Name: "locked", Private: true, Members: []string{"U0OTHER"}})
	f.AddUser(slacktest.User{ID: kai, Name: "kai", Email: "kai@example.com"})
	event := mentionOf("fix the login copy")
	event["channel"] = "G0LOCKED"
	_, err := readerOn(f, settings()).Read(context.Background(), callback("Ev1", event))
	want := "the Slack app lacks one of these scopes: channels:read, groups:read, im:read, mpim:read, so someone must add one of them and reinstall the Slack app"
	if got := domain.SourceReason(err); got != want {
		t.Errorf("reason %q, want %q", got, want)
	}
	if reason, ok := slack.ScopeFault(err); !ok || reason != want {
		t.Errorf("ScopeFault = %q, %v, want %q", reason, ok, want)
	}
}
