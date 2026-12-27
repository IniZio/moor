package slack_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	replyChan  = "C0SHOP"
	replyKai   = "U0KAI"
	replyLinks = "[Pull request #91](https://github.com/oursky/shop-web/pull/91) · [Report v1](https://results.example/7/report)"
	replyMore  = "https://moor.example/tasks/t1"
)

// claims keeps the claim of each reply key in memory, as the store's row does.
type claims struct {
	mu   sync.Mutex
	rows map[string]domain.ClaimRow
}

func newClaims() *claims { return &claims{rows: map[string]domain.ClaimRow{}} }

func (c *claims) ClaimReply(_ context.Context, key string, now time.Time) (domain.ReplyClaim, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, held := c.rows[key]
	if !held {
		c.rows[key] = domain.ClaimRow{ClaimedAt: now}
		return domain.ReplyClaim{State: domain.ClaimWon}, nil
	}
	got := row.Claim(now)
	if got.State == domain.ClaimStale {
		c.rows[key] = domain.ClaimRow{ClaimedAt: now}
		return domain.ReplyClaim{State: domain.ClaimTakenOver}, nil
	}
	return got, nil
}

func (c *claims) PostedReply(_ context.Context, key, at string) error { return c.set(key, at) }

func (c *claims) LostReply(_ context.Context, key string) error {
	return c.set(key, domain.ClaimLostMark)
}

func (c *claims) ReleaseReply(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows[key].At == "" {
		delete(c.rows, key)
	}
	return nil
}

func (c *claims) set(key, at string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.rows[key]
	row.At = at
	c.rows[key] = row
	return nil
}

// replyWorkspace is the fake Slack with Kai in #shop, and Kai's mention there.
type replyWorkspace struct {
	fake    *slacktest.Fake
	mention slacktest.Sent
	claims  *claims
	clock   *clock
}

// clock is the time a replier reads, which a test moves on.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func newReplyWorkspace(t *testing.T, ch slacktest.Channel) *replyWorkspace {
	t.Helper()
	f := slacktest.NewForTest(t)
	f.AddChannel(ch)
	f.AddUser(slacktest.User{ID: replyKai, Name: "kai", DisplayName: "Kai", Email: "kai@example.com"})
	sent, err := f.SendMention(slacktest.Mention{Channel: ch.ID, User: replyKai, Text: "fix the login copy"})
	if err != nil {
		t.Fatal(err)
	}
	return &replyWorkspace{fake: f, mention: sent, claims: newClaims(), clock: &clock{now: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}}
}

func (w *replyWorkspace) replier(hc *http.Client) *slack.Replier {
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	return &slack.Replier{
		Client: slack.Client{API: w.fake.API(), HTTP: hc, Token: func(context.Context) (string, error) { return slacktest.BotToken, nil }},
		Claims: w.claims, Now: w.clock.Now,
	}
}

// origin is where Kai's mention was written, as the said line holds it.
func (w *replyWorkspace) origin() domain.Origin {
	ts := w.mention.TS
	return domain.Origin{
		Surface: domain.SurfaceSlack, Account: "Kai", Ref: replyChan + "/" + ts + "/" + ts,
		URL: "https://" + slacktest.Domain + ".slack.com/archives/" + replyChan + "/p" + strings.ReplaceAll(ts, ".", ""),
	}
}

func (w *replyWorkspace) reply(text string) domain.Reply {
	return domain.Reply{To: w.origin(), Key: "reply-slack-Ev1", Text: text, Links: replyLinks, More: replyMore}
}

func (w *replyWorkspace) posts() []slacktest.Message {
	var out []slacktest.Message
	for _, m := range w.fake.Messages() {
		if m.BotID != "" {
			out = append(out, m)
		}
	}
	return out
}

func TestReplyGoesToTheSlackThreadOnce(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	r := w.replier(nil)
	rep := w.reply("Changed the copy and opened pull request #91")
	first, err := r.Reply(context.Background(), rep)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.Reply(context.Background(), rep)
	if err != nil || again.At != first.At {
		t.Fatalf("the same reply again: %+v %v, want the first's address %q", again, err, first.At)
	}
	posts := w.posts()
	if len(posts) != 1 || w.fake.Count("chat.postMessage") != 1 {
		t.Fatalf("%d posts, %d calls, want one of each", len(posts), w.fake.Count("chat.postMessage"))
	}
	p := posts[0]
	if p.ThreadTS != w.mention.TS || p.MarkdownText != "Changed the copy and opened pull request #91\n\n"+replyLinks {
		t.Errorf("post %+v, want the words then the links, in Kai's thread", p)
	}
	want := "https://" + slacktest.Domain + ".slack.com/archives/" + replyChan + "/p" + strings.ReplaceAll(p.TS, ".", "") + "?thread_ts=" + w.mention.TS + "&cid=" + replyChan
	if first.At != want || first.Moved != "" || first.Earlier != "" {
		t.Errorf("posted %+v, want %q and nothing to say", first, want)
	}
}

func TestALongReplyIsCutWithALinkToTheRestAndKeepsItsLinks(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	words := strings.Repeat("all good ", 1500)
	if _, err := w.replier(nil).Reply(context.Background(), w.reply(words)); err != nil {
		t.Fatal(err)
	}
	posts := w.posts()
	if len(posts) != 1 {
		t.Fatalf("%d posts, want one", len(posts))
	}
	got := posts[0].MarkdownText
	tail := "… [Read the rest in moor](" + replyMore + ")\n\n" + replyLinks
	if n := len([]rune(got)); n > 12000 || !strings.HasSuffix(got, tail) || !strings.HasPrefix(got, "all good all good") {
		t.Errorf("%d characters ending %q, want at most 12000 ending %q", n, got[max(0, len(got)-200):], tail)
	}
}

// answerLost is a link that carries the request to Slack and loses Slack's answer, as a timeout does.
type answerLost struct{ next http.RoundTripper }

func (a answerLost) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := a.next.RoundTrip(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	return nil, context.DeadlineExceeded
}

func TestAPostSlackTookWithoutAnAnswerIsNeverPostedAgain(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	rep := w.reply("Done.")
	_, err := w.replier(&http.Client{Transport: answerLost{http.DefaultTransport}}).Reply(context.Background(), rep)
	if why := domain.SourceReason(err); why != slack.ReplyUnconfirmed {
		t.Fatalf("err %v, reason %q, want %q", err, why, slack.ReplyUnconfirmed)
	}
	_, err = w.replier(nil).Reply(context.Background(), rep)
	if !errors.Is(err, domain.ErrReplyHeld) {
		t.Errorf("a second try: %v, want it held", err)
	}
	if n := len(w.posts()); n != 1 {
		t.Errorf("%d posts, want only the one Slack took", n)
	}
}

func TestAPostSlackAnsweredWithAServerErrorIsNeverPostedAgain(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	w.fake.Fail("chat.postMessage", slacktest.Failure{Error: "internal_error", Status: http.StatusInternalServerError})
	rep := w.reply("Done.")
	if _, err := w.replier(nil).Reply(context.Background(), rep); domain.SourceReason(err) != slack.ReplyUnconfirmed {
		t.Fatalf("err %v, want %q", err, slack.ReplyUnconfirmed)
	}
	if _, err := w.replier(nil).Reply(context.Background(), rep); !errors.Is(err, domain.ErrReplyHeld) {
		t.Errorf("a second try: %v, want it held", err)
	}
	if n := w.fake.Count("chat.postMessage"); n != 1 {
		t.Errorf("%d posts tried, want one", n)
	}
}

func TestARateLimitedReplyTellsTheWaitAndMaySendAgain(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	w.fake.RateLimitOnce("chat.postMessage", 30)
	rep := w.reply("Done.")
	_, err := w.replier(nil).Reply(context.Background(), rep)
	se, ok := errors.AsType[*domain.SourceError](err)
	if !ok || se.Reason != "Slack asked moor to wait 30 seconds before posting again" || se.After != 30*time.Second {
		t.Fatalf("err %v, want the wait Slack asked for", err)
	}
	if _, err := w.replier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatalf("a try after the wait: %v", err)
	}
	if n, posts := w.fake.Count("chat.postMessage"), len(w.posts()); n != 2 || posts != 1 {
		t.Errorf("%d calls and %d posts, want the refused one and one post", n, posts)
	}
}

func TestAReplyWhereTheBotWasRemovedSaysSoAndMaySendAgain(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop", Private: true, Members: []string{replyKai}})
	rep := w.reply("Done.")
	_, err := w.replier(nil).Reply(context.Background(), rep)
	if why := domain.SourceReason(err); why != slack.ReplyNotInChannel {
		t.Fatalf("err %v, reason %q, want %q", err, why, slack.ReplyNotInChannel)
	}
	w.fake.AddChannel(slacktest.Channel{ID: replyChan, Name: "shop", Private: true, Members: []string{replyKai, slacktest.BotUserID}})
	if _, err := w.replier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatalf("once invited again: %v", err)
	}
	if n := len(w.posts()); n != 1 {
		t.Errorf("%d posts, want one", n)
	}
}

func TestAReplyToADeletedMessageSaysSo(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	w.fake.FailOnce("chat.postMessage", "thread_not_found")
	_, err := w.replier(nil).Reply(context.Background(), w.reply("Done."))
	if why := domain.SourceReason(err); why != slack.ReplyThreadGone {
		t.Errorf("err %v, reason %q, want %q", err, why, slack.ReplyThreadGone)
	}
}

func TestTheEyesGoOnTheMentionOnce(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	r := w.replier(nil)
	for range 2 {
		if err := r.Acknowledge(context.Background(), w.origin()); err != nil {
			t.Fatalf("eyes: %v, want already_reacted taken as done", err)
		}
	}
	got := w.fake.Reactions()
	if len(got) != 1 || got[0].Name != "eyes" || got[0].TS != w.mention.TS || got[0].Channel != replyChan {
		t.Errorf("reactions %+v, want the eyes once on Kai's message", got)
	}
}

func TestEyesSlackRefusesSayWhy(t *testing.T) {
	w := newReplyWorkspace(t, slacktest.Channel{ID: replyChan, Name: "shop"})
	w.fake.FailOnce("reactions.add", "missing_scope")
	if err := w.replier(nil).Acknowledge(context.Background(), w.origin()); err == nil || !strings.Contains(err.Error(), "missing_scope") {
		t.Errorf("err %v, want Slack's refusal", err)
	}
}
