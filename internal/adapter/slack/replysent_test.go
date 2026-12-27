package slack_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// refusedLink is an HTTP client whose every dial is refused, so a call through it never leaves the process. Nothing can
// answer it, as a port freed a moment ago can be taken by another test.
func refusedLink() *http.Client {
	refuse := func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	}
	return &http.Client{Transport: &http.Transport{DialContext: refuse}}
}

func TestAReplyThatNeverReachedSlackIsFreeToTryAgain(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply("Done.")
	dead := w.replier(refusedLink())
	_, err := dead.Reply(context.Background(), rep)
	if errors.Is(err, domain.ErrReplyHeld) || domain.SourceReason(err) != slack.ReplyUnreached {
		t.Fatalf("err %v, reason %q, want %q", err, domain.SourceReason(err), slack.ReplyUnreached)
	}
	if _, err := w.replier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatalf("the next try over a working link: %v, want it posted", err)
	}
	if n := len(w.posts()); n != 1 {
		t.Errorf("%d posts, want one", n)
	}
}

// slackThatTakesTheBody is a Slack that reads the whole post, then does to the connection what then does.
func slackThatTakesTheBody(t *testing.T, then func(w http.ResponseWriter, r *http.Request)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		then(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/api/"
}

func TestAReplySentWithoutAnAnswerIsHeld(t *testing.T) {
	cases := map[string]func(w http.ResponseWriter, r *http.Request){
		"hangs": func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"closes": func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		},
	}
	for name, then := range cases {
		t.Run(name, func(t *testing.T) { sentWithoutAnAnswer(t, then) })
	}
}

func sentWithoutAnAnswer(t *testing.T, then func(w http.ResponseWriter, r *http.Request)) {
	t.Helper()
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply("Done.")
	sent := w.replier(&http.Client{Timeout: 500 * time.Millisecond})
	sent.API = slackThatTakesTheBody(t, then)
	if _, err := sent.Reply(context.Background(), rep); domain.SourceReason(err) != slack.ReplyUnconfirmed {
		t.Fatalf("err %v, want %q", err, slack.ReplyUnconfirmed)
	}
	if _, err := w.replier(nil).Reply(context.Background(), rep); !errors.Is(err, domain.ErrReplyHeld) {
		t.Errorf("the next try: %v, want it held", err)
	}
	if n := len(w.posts()); n != 0 {
		t.Errorf("%d posts on the fake, want none", n)
	}
}

// slackAnswering is a Slack that answers every post with answer.
func slackAnswering(t *testing.T, answer string) string {
	t.Helper()
	return slackThatTakesTheBody(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) })
}

func TestAReplySlackPostedInTheChannelSaysSo(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rp := w.replier(nil)
	rp.API = slackAnswering(t, `{"ok":true,"channel":"`+replyChan+`","ts":"1700000999.000100","message":{"ts":"1700000999.000100"}}`)
	got, err := rp.Reply(context.Background(), w.reply("Done."))
	if err != nil {
		t.Fatal(err)
	}
	want := "https://" + slacktest.Domain + ".slack.com/archives/" + replyChan + "/p1700000999000100"
	if got.At != want || got.Moved != slack.ReplyMovedToChannel {
		t.Errorf("posted %+v, want %q and %q", got, want, slack.ReplyMovedToChannel)
	}
}

func TestAReplyLinksWhereSlackSaysItLanded(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rp := w.replier(nil)
	root := w.mention.TS
	rp.API = slackAnswering(t, `{"ok":true,"channel":"`+replyChan+`","ts":"1700000999.000100","message":{"ts":"1700000999.000100","thread_ts":"`+root+`"}}`)
	got, err := rp.Reply(context.Background(), w.reply("Done."))
	if err != nil {
		t.Fatal(err)
	}
	want := "https://" + slacktest.Domain + ".slack.com/archives/" + replyChan + "/p1700000999000100?thread_ts=" + root + "&cid=" + replyChan
	if got.At != want || got.Moved != "" {
		t.Errorf("posted %+v, want %q in the thread", got, want)
	}
}

func TestAStaleClaimIsTakenOverAndSaysTheEarlierPostMayBeThere(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply("Done.")
	if c, err := w.claims.ClaimReply(context.Background(), rep.Key, w.clock.Now()); err != nil || c.State != domain.ClaimWon {
		t.Fatalf("the try that dies: %+v %v", c, err)
	}
	w.clock.Advance(domain.ClaimStaleAfter - time.Second)
	if _, err := w.replier(nil).Reply(context.Background(), rep); !errors.Is(err, domain.ErrReplyHeld) {
		t.Fatalf("before the claim is stale: %v, want it held", err)
	}
	w.clock.Advance(time.Second)
	got, err := w.replier(nil).Reply(context.Background(), rep)
	if err != nil || got.Earlier != slack.ReplyStale || len(w.posts()) != 1 {
		t.Fatalf("once stale: %+v %v, %d posts, want it posted saying %q", got, err, len(w.posts()), slack.ReplyStale)
	}
	again, err := w.replier(nil).Reply(context.Background(), rep)
	if err != nil || again.At != got.At || again.Earlier != "" {
		t.Errorf("again: %+v %v, want the address with nothing more to say", again, err)
	}
}

// cutAt is the words that fit a reply with the workspace's tail.
func cutAt() int {
	tail := "… [Read the rest in moor](" + replyMore + ")\n\n" + replyLinks
	return 12000 - len([]rune(tail)) - 2
}

func posted(t *testing.T, text string) string {
	t.Helper()
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	if _, err := w.replier(nil).Reply(context.Background(), w.reply(text)); err != nil {
		t.Fatal(err)
	}
	ps := w.posts()
	if len(ps) != 1 {
		t.Fatalf("%d posts, want one", len(ps))
	}
	return ps[0].MarkdownText
}

func TestALongReplyIsNeverCutInsideALink(t *testing.T) {
	keep := cutAt()
	words := strings.Repeat("a", keep-10)
	got := posted(t, words+" [the report](https://moor.example/results/7/1) and more words after the link")
	tail := "\n\n… [Read the rest in moor](" + replyMore + ")\n\n" + replyLinks
	if got != words+tail {
		t.Errorf("cut to %q, want the words before the link, then the tail", got[max(0, len(got)-len(tail)-40):])
	}
}

func TestALongUnbrokenWordIsCutAtTheLimit(t *testing.T) {
	keep := cutAt()
	got := posted(t, strings.Repeat("x", 13000))
	tail := "\n\n… [Read the rest in moor](" + replyMore + ")\n\n" + replyLinks
	if got != strings.Repeat("x", keep)+tail || len([]rune(got)) > 12000 {
		t.Errorf("%d characters ending %q, want %d x then the tail", len([]rune(got)), got[max(0, len(got)-len(tail)-20):], keep)
	}
}
