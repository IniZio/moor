package slack_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

const (
	rootLink   = "/archives/C0SHOP/p1800000000000100"
	replyTS    = "1800000000.000200"
	replyLink  = "/archives/C0SHOP/p1800000000000200?thread_ts=" + rootTS + "&cid=C0SHOP"
	fakeSite   = "https://fake-workspace.slack.com"
	gridSite   = "https://acme.enterprise.slack.com"
	linkedText = "oursky/shop-web fix the login copy"
)

func replyOf(text string) map[string]any {
	ev := mentionOf(text)
	ev["ts"], ev["thread_ts"] = replyTS, rootTS
	return ev
}

// The link of a message starts with the address auth.test gives, read once with the bot token and not once per message.
// A reply in a thread links the reply, with the thread's root and the channel in the query, as chat.getPermalink shows.
func TestALinkStartsWithTheAddressAuthTestGivesAndAuthTestIsAskedOnce(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	rd := readerOn(f, settings())
	for i, id := range []string{"Ev1", "Ev2", "Ev3"} {
		if got := mustSaid(t, rd, callback(id, mentionOf(linkedText))).URL; got != fakeSite+rootLink {
			t.Errorf("message %d: url %q, want %q", i+1, got, fakeSite+rootLink)
		}
	}
	if got := mustSaid(t, rd, callback("Ev4", replyOf(linkedText))).URL; got != fakeSite+replyLink {
		t.Errorf("a reply in a thread: url %q, want %q", got, fakeSite+replyLink)
	}
	calls := f.CallsTo("auth.test")
	if len(calls) != 1 || calls[0].Token != slacktest.BotToken {
		t.Errorf("auth.test calls %+v, want one, with the bot token", calls)
	}
}

// An Enterprise Grid workspace has a host that is not a domain word and .slack.com, so the link keeps the host
// auth.test gave whole.
func TestALinkKeepsTheWholeHostOfAnEnterpriseGridWorkspace(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetWorkspaceURL(gridSite + "/")
	rd := readerOn(f, settings())
	if got := mustSaid(t, rd, callback("Ev1", mentionOf(linkedText))).URL; got != gridSite+rootLink {
		t.Errorf("url %q, want %q", got, gridSite+rootLink)
	}
	if got := mustSaid(t, rd, callback("Ev2", replyOf(linkedText))).URL; got != gridSite+replyLink {
		t.Errorf("a reply: url %q, want %q", got, gridSite+replyLink)
	}
}

func warnings(buf *bytes.Buffer) int { return strings.Count(buf.String(), "level=WARN") }

// A workspace address Slack would not give does not stop a line: it is read with no link, one warning says why, and the
// next line that finds the address has its link.
func TestWhenAuthTestFailsALineIsStillReadWithNoLinkAndTheWarningIsOne(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.FailOnce("auth.test", "ratelimited")
	f.FailOnce("auth.test", "ratelimited")
	var logged bytes.Buffer
	rd := readerOn(f, settings())
	rd.Log = slog.New(slog.NewTextHandler(&logged, nil))
	for _, id := range []string{"Ev1", "Ev2"} {
		s := mustSaid(t, rd, callback(id, mentionOf(linkedText)))
		if s.URL != "" || s.By != "kai@example.com" || s.Thread == "" || s.Text != "fix the login copy" {
			t.Errorf("%s: said %+v, want the line read whole with no link", id, s)
		}
	}
	if n := warnings(&logged); n != 1 || !strings.Contains(logged.String(), "auth.test") {
		t.Errorf("%d warnings in %q, want one that names auth.test", n, logged.String())
	}
	if got := mustSaid(t, rd, callback("Ev3", mentionOf(linkedText))).URL; got != fakeSite+rootLink {
		t.Errorf("after the address was found: url %q, want %q", got, fakeSite+rootLink)
	}
	if n := warnings(&logged); n != 1 {
		t.Errorf("%d warnings after it was found, want still one", n)
	}
}

// With Enterprise Grid one app may hear several workspaces: a line from a team other than the one auth.test answered
// for gets no link, since the address is another workspace's.
func TestALineFromAnotherTeamThanTheAddressBelongsToHasNoLink(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	env := callback("Ev1", mentionOf(linkedText))
	var doc map[string]any
	if err := json.Unmarshal(env.Payload, &doc); err != nil {
		t.Fatal(err)
	}
	doc["team_id"] = "T0OTHER"
	env.Payload, _ = json.Marshal(doc)
	if got := mustSaid(t, readerOn(f, settings()), env).URL; got != "" {
		t.Errorf("url %q, want none for another team's line", got)
	}
}
