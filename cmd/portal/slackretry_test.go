package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

func threadKey(channel string, root slacktest.Sent) domain.ThreadKey {
	return domain.ThreadKey{Surface: "slack", Ref: slacktest.Team + "/" + channel + "/" + root.TS}
}

// slackNotes are the texts of a task's note rows, oldest first.
func slackNotes(t *testing.T, p *slackReplica, id domain.TaskID) []string {
	t.Helper()
	rows, err := p.db.EventsAfter(context.Background(), id, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil {
			out = append(out, n.Text)
		}
	}
	return out
}

// Slack answers HTTP 429 to a post it did not make, so the card is posted once Retry-After has passed, and once only.
func TestARateLimitedCardIsPostedOnceAfterRetryAfter(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	r.fake.RateLimitOnce("chat.postMessage", 1)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	got, _ := p.db.ThreadStatus(context.Background(), threadKey(bothChan, root))
	cards := r.bots()
	t.Logf("a 429 with Retry-After 1: %d chat.postMessage, %d messages, status_ref %q", r.posts(), len(cards), got)
	if r.posts() != 2 || len(cards) != 1 || got != cards[0].TS {
		t.Errorf("%d posts, %d messages, status_ref %q, want the card posted on the one retry and its timestamp kept", r.posts(), len(cards), got)
	}
}

// A Retry-After past the bound is not waited for: the claim is given back, the task says why, and nothing is tried
// again until a person mentions moor once more.
func TestARateLimitPastTheBoundIsToldOnTheTask(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	r.fake.RateLimitOnce("chat.postMessage", 60)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, shopChan+"/"+root.TS)
	got, _ := p.db.ThreadStatus(context.Background(), threadKey(shopChan, root))
	notes := strings.Join(slackNotes(t, p, th.Task), "\n")
	t.Logf("a 429 with Retry-After 60: %d chat.postMessage, status_ref %q, notes %q", r.posts(), got, notes)
	if r.posts() != 1 || got != "" || !strings.Contains(notes, "Slack asked moor to wait 60 seconds") {
		t.Errorf("%d posts, status_ref %q, notes %q, want no retry, the claim given back and the wait on the task", r.posts(), got, notes)
	}
}

// A card Slack rate limited past the bound is not lost: the next mention in the thread posts it.
func TestARateLimitedCardIsPostedByTheNextMention(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	r.fake.RateLimitOnce("chat.postMessage", 60)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: "again", ThreadTS: root.TS})
	if cards := r.bots(); len(cards) != 1 || r.posts() != 2 {
		t.Errorf("%d messages after %d posts, want the card the second mention posted", len(cards), r.posts())
	}
}

// Showing a card runs off the read pass: while Slack holds one post unanswered, the same pass routes the next delivery.
func TestASlowSlackHoldsNoDeliveryBehindIt(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	release := r.fake.Hold("chat.postMessage")
	t.Cleanup(release)
	asks := r.mention(slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	starts := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(2)
	began := time.Now()
	p.events.ReadKept(context.Background(), slack.Source, p.front.reader)
	took := time.Since(began)
	t.Logf("one pass over two deliveries with the first post held: %s", took.Round(time.Millisecond))
	if took > 5*time.Second || !strings.HasPrefix(p.outcome(t, starts.EventID), "started task ") {
		t.Errorf("the pass took %s and routed the start as %q, want it done while Slack holds the card", took, p.outcome(t, starts.EventID))
	}
	release()
	eventually(t, "both messages", func() bool { return len(r.bots()) == 2 })
	if got := p.outcome(t, asks.EventID); !strings.HasPrefix(got, "asked which repository") {
		t.Errorf("the held card's delivery reads %q", got)
	}
}
