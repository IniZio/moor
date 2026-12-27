package slack_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

func TestAnEnvelopeIsAckedByItsIDOnlyOnceItsHandlerReturns(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	started, release := make(chan slack.Envelope, 1), make(chan struct{})
	run(t, socketOn(f, &waits{}, func(ctx context.Context, env slack.Envelope) error {
		started <- env
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent, err := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	env := <-started
	if env.ID != sent.EnvelopeID || env.Type != "events_api" || len(env.Payload) == 0 {
		t.Errorf("work got %+v, want the events_api envelope %s with its payload", env, sent.EnvelopeID)
	}
	time.Sleep(50 * time.Millisecond)
	if got := f.Acks(); len(got) != 0 {
		t.Fatalf("acked %+v while the handler still ran, want no ack before the delivery is stored", got)
	}
	close(release)
	eventually(t, "the ack once the handler returned", func() bool { return len(f.Acks()) == 1 })
	if got := f.Acks()[0]; got.EnvelopeID != sent.EnvelopeID {
		t.Errorf("acked %+v, want %s", got, sent.EnvelopeID)
	}
}

func TestAHandlerErrorLeavesTheEnvelopeUnackedSoSlackSendsItAgain(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(0)
	var calls atomic.Int32
	run(t, socketOn(f, &waits{}, func(context.Context, slack.Envelope) error {
		if calls.Add(1) == 1 {
			return errors.New("the store is down")
		}
		return nil
	}))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent, err := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the handler to fail on the first delivery", func() bool { return calls.Load() == 1 })
	if got := f.Acks(); len(got) != 0 {
		t.Fatalf("acked %+v after the handler failed, want the envelope left unacked", got)
	}
	// Slack's own resend is a clock, and a host that stalls the socket for longer than it lets several resends queue
	// behind the first, each acked in turn. So the test sends the one resend itself, once the failure has happened.
	if err := f.Redeliver(sent.EnvelopeID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the resend acked", func() bool { return len(f.Acks()) == 1 })
	tries := attempts(f, sent.EnvelopeID)
	if len(tries) < 2 || calls.Load() < 2 {
		t.Errorf("delivered %v and handled %d times, want a second delivery after the failed handler left the first unacked", tries, calls.Load())
	}
}

// attempts lists the attempt number of each delivery of the envelope, oldest first.
func attempts(f *slacktest.Fake, envelopeID string) []int {
	var out []int
	for _, d := range f.Deliveries() {
		if d.EnvelopeID == envelopeID {
			out = append(out, d.Attempt)
		}
	}
	return out
}
