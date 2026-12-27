package slack_test

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

// A reply that opens with a quote keeps the quote whole, and the words are cut to what is left of Slack's limit.
func TestALongReplyKeepsItsQuoteAndIsCutToWhatIsLeft(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply(strings.Repeat("all good ", 1500))
	rep.Quote = "> try again?  — mia@example.org, typed in moor"
	if _, err := w.replier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatal(err)
	}
	posts := w.posts()
	if len(posts) != 1 {
		t.Fatalf("%d posts, want one", len(posts))
	}
	got := posts[0].MarkdownText
	tail := "… [Read the rest in moor](" + replyMore + ")\n\n" + replyLinks
	if n := len([]rune(got)); n > 12000 || !strings.HasSuffix(got, tail) || !strings.HasPrefix(got, rep.Quote+"\n\nall good all good") {
		t.Errorf("%d characters, starting %q ending %q, want at most 12000 starting with the quote and ending %q", n, got[:min(80, len(got))], got[max(0, len(got)-200):], tail)
	}
}

func TestAShortReplyWithAQuoteIsTheQuoteThenTheWordsThenTheLinks(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply("Tried again.")
	rep.Quote = "> try again?  — mia@example.org, typed in moor"
	if _, err := w.replier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatal(err)
	}
	if got, want := w.posts()[0].MarkdownText, rep.Quote+"\n\nTried again.\n\n"+replyLinks; got != want {
		t.Errorf("posted %q, want %q", got, want)
	}
}
