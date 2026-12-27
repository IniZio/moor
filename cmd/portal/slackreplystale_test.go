package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// A replica that won a reply's claim and died before it posted, as a rollout kills it, holds the reply only until the
// claim is stale: the next try takes it over once, posts, and says the dead try's post may be in the thread.
func TestASlackClaimWhoseReplicaDiedIsTakenOverOnce(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	rep := kaisReply(r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine}))
	db, err := store.Open(context.Background(), r.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if c, err := db.ClaimReply(context.Background(), rep.Key, r.clock.Now()); err != nil || c.State != domain.ClaimWon {
		t.Fatalf("the try that dies: %+v %v", c, err)
	}
	rp := r.slackReplier(nil)
	r.clock.Advance(domain.ClaimStaleAfter - time.Second)
	if _, err := rp.Reply(context.Background(), rep); !errors.Is(err, domain.ErrReplyHeld) {
		t.Fatalf("before the claim is stale: %v, want it held", err)
	}
	r.clock.Advance(time.Second)
	got, err := rp.Reply(context.Background(), rep)
	if err != nil || got.Earlier != slack.ReplyStale {
		t.Fatalf("once stale: %+v %v, want it posted saying %q", got, err, slack.ReplyStale)
	}
	again, err := r.slackReplier(nil).Reply(context.Background(), rep)
	if err != nil || again.At != got.At || again.Earlier != "" {
		t.Errorf("another replica after: %+v %v, want the one address", again, err)
	}
	if n := r.botPosts(); n != 1 {
		t.Errorf("%d posts, want one", n)
	}
}

// refusedLink is an HTTP client whose every dial is refused, so a call through it never leaves the process. Nothing can
// answer it, as a port freed a moment ago can be taken by another test.
func refusedLink() *http.Client {
	refuse := func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	}
	return &http.Client{Transport: &http.Transport{DialContext: refuse}}
}

// A post refused before a byte reached Slack frees the reply's claim in the database, so another replica posts it.
func TestASlackReplyThatNeverReachedSlackIsFreeForAnotherReplica(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	rep := kaisReply(r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine}))
	dead := r.slackReplier(refusedLink())
	if _, err := dead.Reply(context.Background(), rep); errors.Is(err, domain.ErrReplyHeld) || domain.SourceReason(err) != slack.ReplyUnreached {
		t.Fatalf("err %v, want %q", err, slack.ReplyUnreached)
	}
	if _, err := r.slackReplier(nil).Reply(context.Background(), rep); err != nil {
		t.Fatalf("another replica: %v, want it posted", err)
	}
	if n := r.botPosts(); n != 1 {
		t.Errorf("%d posts, want one", n)
	}
}
