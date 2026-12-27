package slack_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// withoutScope is the design's bot scopes less one, the app a person installed without that scope.
func withoutScope(scope string) []string {
	return slices.DeleteFunc(slices.Clone(slacktest.DefaultScopes), func(s string) bool { return s == scope })
}

// wantScopeWords fails the test unless err's reason names scope and says the Slack app must be reinstalled.
func wantScopeWords(t *testing.T, err error, scope string) {
	t.Helper()
	why := domain.SourceReason(err)
	if err == nil || !strings.Contains(why, "the Slack app lacks the "+scope+" scope") || !strings.Contains(why, "reinstall the Slack app") {
		t.Errorf("err %v, reason %q, want it to name %s and say to reinstall the Slack app", err, why, scope)
	}
}

func TestAMentionReadByAnAppWithoutAScopeSaysWhichInWords(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, drop, channel string }{
		{"a public channel without channels:read", "channels:read", shop},
		{"a private channel without groups:read", "groups:read", "G0PRIV"},
		{"a person without users:read", "users:read", shop},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := slacktest.NewForTest(t, slacktest.WithScopes(withoutScope(c.drop)...))
			f.AddChannel(slacktest.Channel{ID: shop, Name: "shop"})
			f.AddChannel(slacktest.Channel{ID: "G0PRIV", Name: "secret", Private: true})
			f.AddUser(slacktest.User{ID: kai, Name: "kai", Email: "kai@example.com"})
			event := mentionOf("fix the login copy")
			event["channel"] = c.channel
			_, err := readerOn(f, settings()).Read(context.Background(), callback("Ev1", event))
			wantScopeWords(t, err, c.drop)
			if reason, ok := slack.ScopeFault(err); !ok || reason != domain.SourceReason(err) {
				t.Errorf("ScopeFault = %q, %v, want the reason %q", reason, ok, domain.SourceReason(err))
			}
		})
	}
}

func TestAReadFailureThatIsNotAScopeIsNoScopeFault(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.FailOnce("users.info", "internal_error")
	_, err := readerOn(f, settings()).Read(context.Background(), callback("Ev1", mentionOf("x")))
	if reason, ok := slack.ScopeFault(err); err == nil || ok {
		t.Errorf("err %v, ScopeFault = %q, %v, want an error that is no scope fault", err, reason, ok)
	}
}

func TestAReplyAndTheCardsOfAnAppWithoutChatWriteNameTheScope(t *testing.T) {
	t.Parallel()
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	w.fake.SetScopes(withoutScope("chat:write")...)
	_, err := w.replier(nil).Reply(context.Background(), w.reply("Done."))
	wantScopeWords(t, err, "chat:write")
	at := slack.Place{Channel: replyChan, Thread: w.mention.TS}
	p := &slack.Poster{API: w.fake.API(), Token: func(context.Context) (string, error) { return slacktest.BotToken, nil }}
	_, err = p.PostStatus(context.Background(), at, slack.Status{})
	wantScopeWords(t, err, "chat:write")
	wantScopeWords(t, p.EditStatus(context.Background(), at, w.mention.TS, slack.Status{}), "chat:write")
	wantScopeWords(t, p.Whisper(context.Background(), at, replyKai, "x"), "chat:write")
}

func TestTheEyesOfAnAppWithoutReactionsWriteNameTheScope(t *testing.T) {
	t.Parallel()
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	w.fake.SetScopes(withoutScope("reactions:write")...)
	wantScopeWords(t, w.replier(nil).Acknowledge(context.Background(), w.origin()), "reactions:write")
}

func TestAnnouncingFromAnAppWithoutChatWriteNamesTheScope(t *testing.T) {
	t.Parallel()
	f := slacktest.NewForTest(t, slacktest.WithScopes(withoutScope("chat:write")...))
	f.AddChannel(slacktest.Channel{ID: shop, Name: "shop"})
	c := &slack.Client{API: f.API(), HTTP: http.DefaultClient, Token: func(context.Context) (string, error) { return slacktest.BotToken, nil }}
	err := c.Announce(context.Background(), shop, domain.Announcement{Repo: shopWeb, Spec: "sweep", URL: "https://moor.example/tasks/9"})
	wantScopeWords(t, err, "chat:write")
}

func TestAnAppLevelTokenWithoutConnectionsWriteNamesTheScope(t *testing.T) {
	t.Parallel()
	f := slacktest.NewForTest(t, slacktest.WithAppScopes())
	s := socketOn(f, &waits{}, ignore)
	s.Token = func(context.Context) (string, error) { return slacktest.AppToken, nil }
	wantRefusal(t, runToItsEnd(t, s), "the token needs the connections:write scope")
}
