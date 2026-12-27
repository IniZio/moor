package main

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

const (
	// noTokenWords is what the portal keeps for Slack while the organisation has no slack-app secret.
	noTokenWords = "Slack is not connected: there is no app-level token"
	// refusedWords is what it keeps once Slack refuses the secret's token.
	refusedWords = "Slack is not connected: Slack refused the app-level token: the token is not valid"
	// longestSeconds is the longest a person waits for the link after saving the secret, as the page's words say seconds.
	longestSeconds = 10 * time.Second
)

// slackTicks is the clock of one front's waits, turned by hand: a wait asks how long it is for, then ends on a tick.
type slackTicks struct {
	asked chan time.Duration
	tick  chan struct{}
}

func newSlackTicks() *slackTicks {
	return &slackTicks{asked: make(chan time.Duration, 64), tick: make(chan struct{}, 64)}
}

func (c *slackTicks) wait(ctx context.Context, d time.Duration) bool {
	select {
	case c.asked <- d:
	default:
	}
	select {
	case <-c.tick:
		return true
	case <-ctx.Done():
		return false
	}
}

// reached waits until the front waits again, and says for how long it asked to.
func (c *slackTicks) reached(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c.asked:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("the front never waited again")
		return 0
	}
}

// slackPair is two replicas on one database, each reading the slack-app secret from it as the portal does and each
// waiting on its own hand-turned clock, with one fake Slack. The secret is not set.
type slackPair struct {
	r       *slackRig
	a, b    *slackReplica
	ca, cb  *slackTicks
	secrets *settings.Service
	kept    [2]*countedLinks
}

func newSlackPair(t *testing.T) *slackPair {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(testKeyB64)
	if err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New(key)
	if err != nil {
		t.Fatal(err)
	}
	r := newSlackRig(t)
	pair := &slackPair{r: r, a: r.replica(nil), b: r.replica(nil), ca: newSlackTicks(), cb: newSlackTicks()}
	for _, side := range []struct {
		p *slackReplica
		c *slackTicks
	}{{pair.a, pair.ca}, {pair.b, pair.cb}} {
		svc := settings.New(side.p.db, yamlParser{}, box, systemClock{}, nil)
		side.p.front.sock.Token = orgSecret(svc, slackAppSecret)
		side.p.front.wait = side.c.wait
		side.p.front.links = pair.counted(side.p)
		if side.p == pair.a {
			pair.secrets = svc
		}
	}
	return pair
}

// counted counts the link states a replica keeps, so a test can tell once it has kept the one that says it is open.
func (s *slackPair) counted(p *slackReplica) *countedLinks {
	c := &countedLinks{surfaceLinks: p.db}
	if p == s.a {
		s.kept[0] = c
	} else {
		s.kept[1] = c
	}
	return c
}

// run starts both fronts and waits until each has found no secret and waits to look again.
func (s *slackPair) run(t *testing.T) (waited time.Duration) {
	t.Helper()
	runFront(t, s.a.front)
	runFront(t, s.b.front)
	waited = s.ca.reached(t)
	if got := s.cb.reached(t); got != waited {
		t.Fatalf("the replicas wait %v and %v for the secret", waited, got)
	}
	return waited
}

// save stores the token as the slack-app secret, as a person does on Settings through one replica.
func (s *slackPair) save(t *testing.T, token string) {
	t.Helper()
	in := domain.OrgSecretSet{Name: domain.SecretKey(slackAppSecret, domain.FieldValue), Value: token, By: kaiPerson}
	if err := s.secrets.SetSecret(context.Background(), in); err != nil {
		t.Fatal(err)
	}
}

func (s *slackPair) remove(t *testing.T) {
	t.Helper()
	if err := s.secrets.RemoveSecret(context.Background(), domain.OrgSecretSet{Name: domain.SecretKey(slackAppSecret, domain.FieldValue)}); err != nil {
		t.Fatal(err)
	}
}

// turn lets one wait of each replica end.
func (s *slackPair) turn() {
	s.ca.tick <- struct{}{}
	s.cb.tick <- struct{}{}
}

// opens saves the secret and turns the clocks once, which is all the replicas need to hold two open sockets.
func (s *slackPair) opens(t *testing.T) {
	t.Helper()
	s.save(t, slacktest.AppToken)
	s.turn()
	if !s.r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatalf("%d sockets open one look after the secret was saved, want both replicas'", s.r.fake.Connections())
	}
	waitLink(t, s.a.db, func(reason string) bool { return reason == "" })
	for deadline := time.Now().Add(5 * time.Second); (s.kept[0].n.Load() < 2 || s.kept[1].n.Load() < 2) && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	s.ca.reached(t)
	s.cb.reached(t)
}

func TestASavedAppTokenOpensEveryReplicasSocketAtItsNextLookAndAMentionIsRead(t *testing.T) {
	t.Parallel()
	s := newSlackPair(t)
	waited := s.run(t)
	if waited > longestSeconds {
		t.Errorf("a replica with no secret looks again after %v, want seconds", waited)
	}
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == noTokenWords }); got != noTokenWords {
		t.Fatalf("the row says %q while there is no secret", got)
	}
	s.opens(t)
	sent := s.r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	s.r.waitAcks(1)
	s.a.pass()
	if out := s.a.outcome(t, sent.EventID); out == "" || out == domain.UnreadDelivery {
		t.Errorf("the mention sent once the link opened has outcome %q, want it read", out)
	}
}

func TestARemovedAppTokenClosesEverySocketAtTheNextLookAndTheRowSaysNoToken(t *testing.T) {
	t.Parallel()
	s := newSlackPair(t)
	s.run(t)
	s.opens(t)
	s.remove(t)
	s.turn()
	if !s.r.fake.WaitConnections(0, 5*time.Second) {
		t.Fatalf("%d sockets still open after the secret was removed", s.r.fake.Connections())
	}
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == noTokenWords }); got != noTokenWords {
		t.Errorf("the row says %q after the secret was removed, want %q", got, noTokenWords)
	}
}

func TestAWrongAppTokenReplacingTheRightOneShowsSlacksRefusalAndTheRightOneOpensTheSocketsAgain(t *testing.T) {
	t.Parallel()
	s := newSlackPair(t)
	s.run(t)
	s.opens(t)
	s.save(t, "xapp-not-the-token")
	s.turn()
	if !s.r.fake.WaitConnections(0, 5*time.Second) {
		t.Fatalf("%d sockets still open on a token that was replaced", s.r.fake.Connections())
	}
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == refusedWords }); got != refusedWords {
		t.Fatalf("the row says %q after the wrong token, want Slack's refusal %q", got, refusedWords)
	}
	s.ca.reached(t)
	s.cb.reached(t)
	s.save(t, slacktest.AppToken)
	s.turn()
	if !s.r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatalf("%d sockets open one look after the right token was saved, want both replicas'", s.r.fake.Connections())
	}
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == "" }); got != "" {
		t.Errorf("the row says %q once the right token opened the sockets", got)
	}
}

// A token Slack refused is read from the secret at each look but offered to Slack again only once it changed, or a
// minute on: looking often must not ask Slack often.
func TestARefusedAppTokenIsNotOfferedToSlackAtEachLook(t *testing.T) {
	t.Parallel()
	s := newSlackPair(t)
	s.run(t)
	s.save(t, "xapp-not-the-token")
	s.turn()
	waitLink(t, s.a.db, func(reason string) bool { return reason == refusedWords })
	for deadline := time.Now().Add(5 * time.Second); s.r.fake.Count("apps.connections.open") < 2 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	asked := s.r.fake.Count("apps.connections.open")
	for range 3 {
		s.turn()
	}
	for deadline := time.Now().Add(5 * time.Second); len(s.ca.tick)+len(s.cb.tick) > 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	time.Sleep(100 * time.Millisecond)
	if got := s.r.fake.Count("apps.connections.open"); got != asked {
		t.Errorf("Slack was asked %d more times for a link with a token it refused, want none", got-asked)
	}
}
