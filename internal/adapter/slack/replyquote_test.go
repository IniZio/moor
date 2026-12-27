package slack_test

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// A reply that opens with a quote keeps the quote whole, and the words are cut to what is left of Slack's limit.
func TestALongReplyKeepsItsQuoteAndIsCutToWhatIsLeft(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply(strings.Repeat("all good ", 1500))
	rep.Unasked = domain.UnaskedAt(rep.To, &domain.MessageData{By: "mia@example.org", Text: "try again?"}, "")
	if _, err := w.replier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatal(err)
	}
	posts := w.posts()
	if len(posts) != 1 {
		t.Fatalf("%d posts, want one", len(posts))
	}
	got := posts[0].MarkdownText
	tail := "… [Read the rest in moor](" + replyMore + ")\n\n" + replyLinks
	if n := len([]rune(got)); n > 12000 || !strings.HasSuffix(got, tail) || !strings.HasPrefix(got, rep.Unasked.Quote()+"\n\nall good all good") {
		t.Errorf("%d characters, starting %q ending %q, want at most 12000 starting with the quote and ending %q", n, got[:min(80, len(got))], got[max(0, len(got)-200):], tail)
	}
}

func TestAShortReplyWithAQuoteIsTheQuoteThenTheWordsThenTheLinks(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply("Tried again.")
	rep.Unasked = domain.UnaskedAt(rep.To, &domain.MessageData{By: "mia@example.org", Text: "try again?"}, "")
	if _, err := w.replier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatal(err)
	}
	if got, want := w.posts()[0].MarkdownText, rep.Unasked.Quote()+"\n\nTried again.\n\n"+replyLinks; got != want {
		t.Errorf("posted %q, want %q", got, want)
	}
}

// A post of the last words alone at a thread posts them as the words, escaped, with the claim already posted found and
// not posted again.
func TestLastWordsArePostedEscapedAndAPostedClaimIsFoundNotPostedAgain(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply("")
	rep.Unasked = domain.UnaskedAt(rep.To, nil, "<!here> done & dusted")
	first, err := w.replier(nil).Reply(context.Background(), rep)
	if err != nil || first.Before {
		t.Fatalf("first post %+v, err %v", first, err)
	}
	again, err := w.replier(nil).Reply(context.Background(), rep)
	if err != nil || !again.Before || again.At != first.At {
		t.Errorf("second post %+v, err %v, want the first found and nothing posted now", again, err)
	}
	if got, want := w.posts()[0].MarkdownText, "&lt;!here&gt; done &amp; dusted\n\n"+replyLinks; got != want || len(w.posts()) != 1 {
		t.Errorf("posted %q (%d posts), want one post %q", got, len(w.posts()), want)
	}
}
