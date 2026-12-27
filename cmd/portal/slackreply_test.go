package main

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
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// slackReplier is one replica's Slack replies and eyes, over its own pool on the rig's database.
func (r *slackRig) slackReplier(hc *http.Client) *slack.Replier {
	r.t.Helper()
	db, err := store.Open(context.Background(), r.dsn)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(db.Close)
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	return &slack.Replier{Client: slack.Client{API: r.fake.API(), HTTP: hc, Token: func(context.Context) (string, error) { return slacktest.BotToken, nil }}, Claims: db, Now: r.clock.Now}
}

// kaisReply is the agent's reply to Kai's mention sent, in #shop.
func kaisReply(sent slacktest.Sent) domain.Reply {
	return domain.Reply{
		To:  domain.Origin{Surface: domain.SurfaceSlack, Account: "Kai", Ref: shopChan + "/" + sent.TS + "/" + sent.TS, URL: "https://fake-workspace.slack.com/archives/" + shopChan + "/p" + strings.ReplaceAll(sent.TS, ".", "")},
		Key: "reply-slack-" + sent.EventID, Text: "Changed the copy.",
	}
}

func (r *slackRig) botPosts() int {
	n := 0
	for _, m := range r.fake.Messages() {
		if m.BotID != "" {
			n++
		}
	}
	return n
}

func TestTwoReplicasReplyingAtOnceToASlackMentionPostOnce(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	rep := kaisReply(r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine}))
	replicas := []*slack.Replier{r.slackReplier(nil), r.slackReplier(nil)}
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() {
			<-start
			_, errs[i] = replicas[i%2].Reply(context.Background(), rep)
		})
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil && !errors.Is(err, domain.ErrReplyHeld) {
			t.Errorf("try %d: %v, want posted or held", i, err)
		}
	}
	at, err := replicas[1].Reply(context.Background(), rep)
	if err != nil || !strings.HasPrefix(at.At, "https://fake-workspace.slack.com/archives/"+shopChan+"/p") {
		t.Errorf("after the race: %+v %v, want the one reply's address", at, err)
	}
	if n, calls := r.botPosts(), r.fake.Count("chat.postMessage"); n != 1 || calls != 1 {
		t.Errorf("%d posts from %d calls, want one", n, calls)
	}
}

// answerDropped carries a request to Slack and loses the answer, as a timeout after Slack took the post does.
type answerDropped struct{}

func (answerDropped) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	return nil, context.DeadlineExceeded
}

func TestAReplySlackDidNotConfirmIsHeldOnEveryReplica(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	rep := kaisReply(r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine}))
	if _, err := r.slackReplier(&http.Client{Transport: answerDropped{}}).Reply(context.Background(), rep); domain.SourceReason(err) != slack.ReplyUnconfirmed {
		t.Fatalf("err %v, want %q", err, slack.ReplyUnconfirmed)
	}
	if _, err := r.slackReplier(nil).Reply(context.Background(), rep); !errors.Is(err, domain.ErrReplyHeld) {
		t.Errorf("another replica: %v, want it held", err)
	}
	if n := r.botPosts(); n != 1 {
		t.Errorf("%d posts, want only the one Slack took", n)
	}
}

func TestARateLimitedReplyIsFreeForAnotherReplicaToSend(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	rep := kaisReply(r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine}))
	r.fake.RateLimitOnce("chat.postMessage", 2)
	if _, err := r.slackReplier(nil).Reply(context.Background(), rep); err == nil || errors.Is(err, domain.ErrReplyHeld) {
		t.Fatalf("err %v, want the rate limit", err)
	}
	if _, err := r.slackReplier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatalf("another replica after the wait: %v", err)
	}
	if n := r.botPosts(); n != 1 {
		t.Errorf("%d posts, want one", n)
	}
}

// eyesRig wires the rig's replicas with the portal's hands, which put the eyes on each line moor took.
func eyesRig(t *testing.T) *slackRig {
	t.Helper()
	r := newSlackRig(t)
	h := heardHands{Hands: noHands{}, at: surfaces{slack: r.slackReplier(nil)}, show: func(ctx context.Context, fn func(context.Context)) { fn(ctx) }}
	r.hands, r.seen = h, h
	return r
}

type noHands struct{}

func (noHands) HandHeld(context.Context, domain.TaskID, domain.MessageData) {}

func TestEachSlackLineMoorTakesGetsTheEyesOnce(t *testing.T) {
	t.Parallel()
	r := eyesRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	first := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: "EvFIRST"})
	r.waitAcks(1)
	p.pass()
	r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: "EvFIRST"})
	r.waitAcks(2)
	p.pass()
	later := r.mention(slacktest.Mention{Channel: shopChan, User: slackMei, Text: "also the footer", ThreadTS: first.TS})
	r.waitAcks(3)
	p.pass()
	if th, _ := p.thread(t, shopChan+"/"+first.TS); th.Task == "" {
		t.Fatal("no task started")
	}
	got := r.fake.Reactions()
	if len(got) != 2 || got[0].TS != first.TS || got[1].TS != later.TS || got[0].Name != "eyes" || got[1].Name != "eyes" {
		t.Errorf("reactions %+v, want the eyes once on the start and once on the later line", got)
	}
	if n := r.fake.Count("reactions.add"); n != 2 {
		t.Errorf("%d reactions.add calls, want one for each line", n)
	}
}

func TestEyesSlackRefusesBlockNothing(t *testing.T) {
	t.Parallel()
	r := eyesRig(t)
	r.fake.FailOnce("reactions.add", "missing_scope")
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	if th, found := p.thread(t, shopChan+"/"+sent.TS); !found || th.Task == "" {
		t.Errorf("thread %+v %v, want the task started all the same", th, found)
	}
	if n := r.fake.Count("reactions.add"); n != 1 {
		t.Errorf("%d reactions.add calls, want one that Slack refused", n)
	}
}
