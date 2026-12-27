package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// heldStatus has the status store of p mark the thread of root claimed and its post held by Slack: what a card finds
// when another card of the thread is being posted now.
func heldStatus(t *testing.T, p *slackReplica, channel string, root slacktest.Sent) {
	t.Helper()
	eventually(t, "the thread's post in flight", func() bool {
		got, err := p.db.ThreadStatus(context.Background(), threadKey(channel, root))
		return err == nil && got == domain.StatusPosting
	})
}

// read routes the kept deliveries on p without waiting for the cards it shows, which Slack may hold.
func (p *slackReplica) read() { p.events.ReadKept(context.Background(), slack.Source, p.front.reader) }

// done waits up to d for wait to return and says whether it did.
func done(wait func(), d time.Duration) (chan struct{}, bool) {
	ch := make(chan struct{})
	go func() { defer close(ch); wait() }()
	select {
	case <-ch:
		return ch, true
	case <-time.After(d):
		return ch, false
	}
}

// waitingThenNamed is Kai's mention in #both that asks which repository, its card held by Slack on asks, and Kai's
// mention in the thread naming shop-api routed on starts while the card is still being posted.
func waitingThenNamed(t *testing.T, r *slackRig, asks, starts *slackReplica) (slacktest.Sent, func()) {
	t.Helper()
	release := r.fake.Hold("chat.postMessage")
	t.Cleanup(release)
	root := r.mention(slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	asks.read()
	heldStatus(t, asks, bothChan, root)
	named := r.mention(slacktest.Mention{Channel: bothChan, User: slackKai, Text: "shop-api please", ThreadTS: root.TS})
	r.waitAcks(2)
	starts.read()
	if got := starts.outcome(t, named.EventID); !strings.HasPrefix(got, "started task ") {
		t.Fatalf("the named mention reads %q, want a start", got)
	}
	return root, release
}

// theStatusOnly fails unless the thread of root holds one message, the card turned into the status of shop-api.
func theStatusOnly(t *testing.T, r *slackRig, root slacktest.Sent) {
	t.Helper()
	msgs := r.bots()
	t.Logf("a status while the card is in flight: %d messages, %d chat.postMessage, %d chat.update", len(msgs), r.posts(), r.updates())
	if len(msgs) != 1 || msgs[0].ThreadTS != root.TS {
		t.Fatalf("messages %+v, want the one card in the thread", msgs)
	}
	_, _, buttons := buttonsOf(t, msgs[0])
	if buttons || !strings.HasPrefix(msgs[0].Text, "*shop-api* · ") || !strings.Contains(msgs[0].Text, "runs on Kai's key") || r.posts() != 1 || r.updates() != 1 {
		t.Errorf("text %q, buttons %v, %d posts, %d edits, want the card edited once into the status of shop-api", msgs[0].Text, buttons, r.posts(), r.updates())
	}
}

// A mention that names the repository while the card that asks which is still being posted: the claim on the thread is a
// post in flight, not one whose timestamp was lost, so the status waits for the card and turns it into the status.
func TestAStatusWhileItsThreadsCardIsInFlightTurnsTheCardIntoTheStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root, release := waitingThenNamed(t, r, p, p)
	time.Sleep(time.Second)
	release()
	p.status.wait()
	theStatusOnly(t, r, root)
}

// The same on two replicas: one posts the card, the other routes the named mention while the card is in flight.
func TestAStatusOnAnotherReplicaWhileTheCardIsInFlightTurnsTheCardIntoTheStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	a := linkedReplica(t, r)
	b := r.replica(nil)
	root, release := waitingThenNamed(t, r, a, b)
	time.Sleep(300 * time.Millisecond)
	release()
	a.status.wait()
	b.status.wait()
	theStatusOnly(t, r, root)
}

// A task that ends while its status is being posted: the end waits for the post and edits it, so the thread says how the
// task ended.
func TestAnEndWhileTheStatusIsInFlightEditsItOnceItIsPosted(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	release := r.fake.Hold("chat.postMessage")
	t.Cleanup(release)
	root := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.read()
	heldStatus(t, p, shopChan, root)
	th, _ := p.thread(t, shopChan+"/"+root.TS)
	if _, err := p.tasks.Cancel(context.Background(), th.Task); err != nil {
		t.Fatal(err)
	}
	ended, early := done(p.ends.wait, time.Second)
	release()
	<-ended
	p.status.wait()
	msgs := r.bots()
	t.Logf("an end while the status is in flight: end done before the post %v, %d messages, %d chat.postMessage, %d chat.update", early, len(msgs), r.posts(), r.updates())
	if len(msgs) != 1 || msgs[0].Text != statusLine("stopped", th.Task) || r.posts() != 1 {
		t.Errorf("messages %+v, %d posts, want the one status saying %q", msgs, r.posts(), statusLine("stopped", th.Task))
	}
}

// deadHolder is the store of a replica that went down once its post was made, before it stored anything more.
type deadHolder struct{ statusStore }

func (deadHolder) KeepStatus(context.Context, domain.ThreadKey, string) (bool, error) {
	return false, errors.New("the portal went down")
}

func (deadHolder) LoseStatus(context.Context, domain.ThreadKey) error {
	return errors.New("the portal went down")
}

// A claim with no timestamp older than its post can take is a post whose holder died: nothing posts or edits the thread
// again, and the task says why its thread shows no status.
func TestAClaimOlderThanItsPostCanTakeIsLostAndToldOnTheTask(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.statusWrap = func(s statusStore) statusStore { return deadHolder{s} }
	crashed := linkedReplica(t, r)
	root := r.mentionAndPass(crashed, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	th, _ := crashed.thread(t, shopChan+"/"+root.TS)
	r.statusWrap = nil
	next := r.replica(nil)
	next.status.now = func() time.Time { return time.Now().Add(statusSettles) }
	next.status.Show(context.Background(), domain.Card{Kind: domain.CardStatus, Thread: threadKey(shopChan, root), Task: th.Task, Starter: "Kai"})
	next.status.wait()
	if _, err := next.tasks.Cancel(context.Background(), th.Task); err != nil {
		t.Fatal(err)
	}
	next.ends.wait()
	notes := strings.Join(slackNotes(t, next, th.Task), "\n")
	t.Logf("a claim past the bound: %d chat.postMessage, %d chat.update, notes %q", r.posts(), r.updates(), notes)
	if r.posts() != 1 || r.updates() != 0 || !strings.Contains(notes, "The Slack thread shows no status, as Slack did not confirm the post") ||
		!strings.Contains(notes, "The Slack status does not say how the task ended, as Slack did not confirm the post") {
		t.Errorf("%d posts, %d edits, notes %q, want the one message, no edit and both told on the task", r.posts(), r.updates(), notes)
	}
}
