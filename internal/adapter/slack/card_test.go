package slack_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

func running() slack.Status {
	return slack.Status{
		Repo: shopWeb, Title: "Fix the login copy", Starter: "Kai", OwnKey: true,
		Access: "may read and push", Link: "https://moor.test/tasks/7",
	}
}

// The first line of a thread is the design's: repository, title, whose key, what it may do, and a link.
func TestTheStatusOfAStartIsTheDesignsLine(t *testing.T) {
	t.Parallel()
	want := "*shop-web* · Fix the login copy · runs on Kai's key · may read and push · <https://moor.test/tasks/7|Open in moor>"
	if got := running().Text(); got != want {
		t.Errorf("status %q, want %q", got, want)
	}
}

// A live task's status links its Screen tab before the link to the task, and an ended one has no such link.
func TestAStatusLinksTheScreenBeforeTheTaskOnlyWhileTheTaskLives(t *testing.T) {
	t.Parallel()
	s := running()
	s.Watch = "https://moor.test/tasks/7/screen"
	want := "*shop-web* · Fix the login copy · runs on Kai's key · may read and push · <https://moor.test/tasks/7/screen|Watch> · <https://moor.test/tasks/7|Open in moor>"
	if got := s.Text(); got != want {
		t.Errorf("live status %q, want %q", got, want)
	}
	s.Words, s.Ended = "done", true
	if got := s.Text(); strings.Contains(got, "Watch") {
		t.Errorf("ended status %q, want no Watch", got)
	}
}

// An end says one word, and a link back to moor for the rest: why a task failed is not said in a public channel.
func TestAnEndedTaskSaysOneWordEach(t *testing.T) {
	t.Parallel()
	for _, word := range []string{"done", "failed", "stopped", "unanswered"} {
		s := running()
		s.Words, s.Ended = word, true
		want := "*shop-web* · Fix the login copy · " + word + " · <https://moor.test/tasks/7|Open in moor>"
		if got := s.Text(); got != want {
			t.Errorf("%s says %q, want %q", word, got, want)
		}
	}
}

// Text a person typed is literal in Slack's markup, and the title is one short line.
func TestATitleIsOneLiteralShortLine(t *testing.T) {
	t.Parallel()
	s := running()
	s.Title = "fix <!channel> & the\nfooter " + strings.Repeat("long ", 40)
	got := s.Text()
	if strings.Contains(got, "<!channel>") || strings.Contains(got, "\n") || !strings.Contains(got, "&lt;!channel&gt; &amp; the footer") {
		t.Errorf("status %q, want the title on one line with its markup made literal", got)
	}
	if n := len([]rune(got)); n > 200 {
		t.Errorf("status of %d characters, want the title cut", n)
	}
}

func postedTo(t *testing.T, f *slacktest.Fake, channel string) []slacktest.Message {
	t.Helper()
	var out []slacktest.Message
	for _, m := range f.Messages() {
		if m.BotID != "" && m.Channel == channel {
			out = append(out, m)
		}
	}
	return out
}

func posterOn(f *slacktest.Fake) *slack.Poster {
	return &slack.Poster{API: f.API(), Token: func(context.Context) (string, error) { return slacktest.BotToken, nil }}
}

type block struct {
	Type     string                 `json:"type"`
	BlockID  string                 `json:"block_id"`
	Text     *struct{ Text string } `json:"text"`
	Elements []struct {
		Type     string `json:"type"`
		Text     any    `json:"text"`
		ActionID string `json:"action_id"`
		Value    string `json:"value"`
	} `json:"elements"`
}

func blocksOf(t *testing.T, m slacktest.Message) []block {
	t.Helper()
	var bs []block
	if err := json.Unmarshal([]byte(m.Blocks), &bs); err != nil {
		t.Fatalf("blocks %q: %v", m.Blocks, err)
	}
	return bs
}

// A card for a channel that names two repositories has one button for each, which carries the repository the reader
// picks, in a thread, with no hint to edit settings.
func TestAPickCardHasOneButtonPerRepositoryInTheThread(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	at := slack.Place{Channel: shop, Thread: rootTS}
	ts, err := posterOn(f).PostAsk(context.Background(), at, slack.Ask{Starter: "Kai", Choices: []domain.Repo{shopWeb, shopAPI}})
	if err != nil || ts == "" {
		t.Fatalf("PostAsk = %q, %v", ts, err)
	}
	msgs := postedTo(t, f, shop)
	if len(msgs) != 1 || msgs[0].TS != ts || msgs[0].ThreadTS != rootTS {
		t.Fatalf("posted %+v, want one message at %s in the thread %s", msgs, ts, rootTS)
	}
	bs := blocksOf(t, msgs[0])
	values, ids := buttonsOf(bs)
	if hints := slices.IndexFunc(bs, func(b block) bool { return b.Type == "context" }); hints >= 0 {
		t.Errorf("block %+v, want no hint when the channel names these repositories", bs[hints])
	}
	if strings.Join(values, " ") != shopWeb.String()+" "+shopAPI.String() {
		t.Errorf("buttons carry %v, want the two repositories as host/owner/name", values)
	}
	if ids[0] == ids[1] || !strings.HasPrefix(ids[0], slack.PickAction) || !strings.HasPrefix(ids[1], slack.PickAction) {
		t.Errorf("action ids %v, want each unique and a pick", ids)
	}
	if bs[0].Text == nil || bs[0].Text.Text != "Which repository, Kai?" {
		t.Errorf("first block %+v, want the question to Kai", bs[0])
	}
}

// A channel that names none gets every repository, and the way to name this channel in a repository's settings.
func TestAPickCardForEveryRepositoryTellsHowToNameTheChannel(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	if _, err := posterOn(f).PostAsk(context.Background(), slack.Place{Channel: shop, Thread: rootTS}, slack.Ask{Starter: "Kai", Every: true, Choices: []domain.Repo{shopWeb, acmeAPI, shopAPI}}); err != nil {
		t.Fatal(err)
	}
	bs := blocksOf(t, postedTo(t, f, shop)[0])
	last := bs[len(bs)-1]
	if last.Type != "context" || !strings.Contains(string(mustJSON(last)), "Or add `slack: #this-channel` to a repository's settings.") {
		t.Errorf("last block %+v, want the design's sentence", last)
	}
}

// buttonsOf lists the value and the action id of each button of the blocks.
func buttonsOf(bs []block) (values, ids []string) {
	for _, b := range bs {
		for _, e := range b.Elements {
			if e.Type == "button" {
				values, ids = append(values, e.Value), append(ids, e.ActionID)
			}
		}
	}
	return values, ids
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// Two repositories that share a name are told apart by their owner, and a long list is cut at what Slack takes.
func TestButtonsNameTheOwnerOnlyWhereTwoRepositoriesShareAName(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	if _, err := posterOn(f).PostAsk(context.Background(), slack.Place{Channel: shop, Thread: rootTS}, slack.Ask{Starter: "Kai", Choices: []domain.Repo{shopWeb, shopAPI, acmeAPI}}); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, b := range blocksOf(t, postedTo(t, f, shop)[0]) {
		for _, e := range b.Elements {
			if e.Type == "button" {
				labels = append(labels, e.Text.(map[string]any)["text"].(string))
			}
		}
	}
	if strings.Join(labels, " | ") != "shop-web | oursky/shop-api | acme/shop-api" {
		t.Errorf("labels %v, want owner/name only for the two shop-api", labels)
	}
}

// What a person presses on the card reads back as a pick of that thread, by that person, with their id on Slack for a
// note to them alone.
func TestAPressOnTheCardReadsAsAPickOfItsThread(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(0)
	out := reads(t, f, readerOn(f, settings()))
	root, err := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	nextOf(t, out)
	ts, err := posterOn(f).PostAsk(context.Background(), slack.Place{Channel: shop, Thread: root.TS}, slack.Ask{Starter: "Kai", Choices: []domain.Repo{shopWeb, shopAPI}})
	if err != nil {
		t.Fatal(err)
	}
	card, _ := f.Message(shop, ts)
	var pressed block
	for _, b := range blocksOf(t, card) {
		if b.Type == "actions" {
			pressed = b
		}
	}
	e := pressed.Elements[1]
	if _, err := f.PressButton(slacktest.Press{User: kai, Channel: shop, MessageTS: ts, ActionID: e.ActionID, BlockID: pressed.BlockID, Value: e.Value}); err != nil {
		t.Fatal(err)
	}
	in := nextOf(t, out)
	want := domain.Pick{Thread: "T0FAKE/" + shop + "/" + root.TS, By: "kai@example.com", Who: kai, Repo: shopAPI}
	if in.Pick == nil || *in.Pick != want {
		t.Errorf("pick %+v, want %+v", in.Pick, want)
	}
}

// A note goes to one person, in the thread, and is not a message anyone else reads.
func TestANoteGoesToOnePersonInTheThread(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	if err := posterOn(f).Whisper(context.Background(), slack.Place{Channel: shop, Thread: rootTS}, kai, "Only Kai can pick: the task runs on Kai's key."); err != nil {
		t.Fatal(err)
	}
	es := f.Ephemerals()
	if len(es) != 1 || es[0].User != kai || es[0].ThreadTS != rootTS || es[0].Text != "Only Kai can pick: the task runs on Kai's key." || len(postedTo(t, f, shop)) != 0 {
		t.Errorf("ephemerals %+v, messages %+v, want one note to Kai in the thread and no message", es, postedTo(t, f, shop))
	}
}

func TestEditingAStatusChangesTheMessageItPostedAndFailsPlainly(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	p, at := posterOn(f), slack.Place{Channel: shop, Thread: rootTS}
	ts, err := p.PostStatus(context.Background(), at, running())
	if err != nil {
		t.Fatal(err)
	}
	done := running()
	done.Words, done.Ended = "done", true
	if err := p.EditStatus(context.Background(), at, ts, done); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.Message(shop, ts); !strings.Contains(m.Blocks, "done") || m.Edits != 1 || len(postedTo(t, f, shop)) != 1 {
		t.Errorf("message %+v, want the one message edited once to say done", m)
	}
	err = p.EditStatus(context.Background(), slack.Place{Channel: "C0NONE", Thread: rootTS}, ts, done)
	if err == nil || domain.SourceReason(err) != slack.ReplyNotInChannel {
		t.Errorf("edit in a channel the bot cannot see: %v, want a reason a person reads", err)
	}
}

// What Slack's answer proves: a refusal and an HTTP 429 posted nothing, the 429 with its Retry-After, so the caller may
// try again; a server error may have posted; an ok posted at its timestamp.
func TestWhatSlacksAnswerToAPostProves(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	p, at := posterOn(f), slack.Place{Channel: shop, Thread: rootTS}
	outcome := func() slack.Outcome {
		ts, err := p.PostStatus(context.Background(), at, running())
		return slack.OutcomeOf(ts, err)
	}
	f.FailOnce("chat.postMessage", "channel_not_found")
	refused := outcome()
	f.FailOnce("chat.postMessage", "internal_error")
	busy := outcome()
	f.RateLimitOnce("chat.postMessage", 7)
	limited := outcome()
	posted := outcome()
	t.Logf("refused %+v, internal_error %+v, 429 %+v, ok %+v", refused, busy, limited, posted)
	if refused.Sent != slack.NotPosted || busy.Sent != slack.Unknown || posted.Sent != slack.Posted || posted.TS == "" {
		t.Errorf("refused %+v, internal error %+v, ok %+v, want not posted, unknown, posted with its ts", refused, busy, posted)
	}
	if limited.Sent != slack.NotPosted || limited.After != 7*time.Second || !strings.Contains(limited.Reason, "wait 7 seconds") {
		t.Errorf("rate limited %+v, want not posted with Retry-After 7s and the wait in words", limited)
	}
}

func TestAThreadKeyReadsIntoItsChannelAndRoot(t *testing.T) {
	t.Parallel()
	at, err := slack.PlaceOf("T0FAKE/C0SHOP/1800000000.000100")
	if err != nil || at != (slack.Place{Channel: "C0SHOP", Thread: "1800000000.000100"}) {
		t.Errorf("PlaceOf = %+v, %v", at, err)
	}
	for _, bad := range []string{"", "T/C", "T//1.1", "/C/1.1"} {
		if _, err := slack.PlaceOf(bad); err == nil {
			t.Errorf("PlaceOf(%q) read a thread, want an error", bad)
		}
	}
}
