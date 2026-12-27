package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/web"
)

const (
	// noTokenWords is what the portal keeps for Slack while the organisation has no slack-app secret.
	noTokenWords = "Slack is not connected: there is no app-level token"
	// refusedWords is what it keeps once Slack refuses the secret's token.
	refusedWords = "Slack is not connected: Slack refused the app-level token: the token is not valid"
	// unreadableWords is what it keeps while the slack-app secret holds a value the portal's key does not open.
	unreadableWords = "Slack is not connected: the saved app-level token cannot be read, so someone must save it again"
	// seconds is the longest a person waits for the link after saving the secret, as the page's words say seconds.
	seconds = 10 * time.Second
)

// slackTicks is the clock of one front's looks or waits, turned by hand: a wait asks how long it is for, then ends on a tick.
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
// looking at it on its own hand-turned clock, with one fake Slack. The secret is not set.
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
		side.p.front.look = side.c.wait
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

// turn lets one look of each replica end.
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
	if waited > seconds {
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

// A database that fails the read of the secret says nothing of the token: no reason is kept, and the socket tries again.
func TestASecretReadTheDatabaseFailsKeepsNoReason(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.front.sock.Token = func(context.Context) (string, error) { return "", errors.New("the database is down") }
	links := &countedLinks{surfaceLinks: p.db}
	p.front.links = links
	backoff := newSlackTicks()
	p.front.sock.Wait = backoff.pause
	runFront(t, p.front)
	for range 3 {
		backoff.reached(t)
		backoff.tick <- struct{}{}
	}
	backoff.reached(t)
	if n := links.n.Load(); n != 0 {
		t.Errorf("the link state was kept %d times while the database failed, want never", n)
	}
	if got, found, err := p.db.SurfaceLink(context.Background(), "slack"); err != nil || found {
		t.Errorf("the row says %q (kept %v, %v) while the database failed, want none kept", got, found, err)
	}
}

func (c *slackTicks) pause(ctx context.Context, d time.Duration) error {
	if c.wait(ctx, d) {
		return nil
	}
	return fmt.Errorf("the backoff: %w", ctx.Err())
}

// idleHour runs one replica whose secret read gives token and err for an hour of its own clocks, and counts the reads
// of the secret after its first try and the writes of the link state.
func idleHour(t *testing.T, token string, err error) (r *slackRig, reads, writes int32) {
	t.Helper()
	r = newSlackRig(t)
	p := r.replica(nil)
	var n atomic.Int32
	p.front.sock.Token = func(context.Context) (string, error) { n.Add(1); return token, err }
	links := &countedLinks{surfaceLinks: p.db}
	p.front.links = links
	looks, waits := newSlackTicks(), newSlackTicks()
	p.front.look, p.front.wait = looks.wait, waits.wait
	runFront(t, p.front)
	for hour := time.Duration(0); hour < time.Hour; waits.tick <- struct{}{} {
		every := waits.reached(t)
		hour += every
		for look := range int(every / slackLookEvery) {
			if d := looks.reached(t); d != slackLookEvery {
				t.Fatalf("a look waits %v, want %v", d, slackLookEvery)
			}
			if look < int(every/slackLookEvery)-1 {
				looks.tick <- struct{}{}
			}
		}
	}
	waits.reached(t)
	return r, n.Load() - 1, links.n.Load()
}

// An idle hour with no secret: the replica reads the secret at each look, 720 reads, and writes its reason at the
// start and again each slow wait, at most 13 writes.
func TestAnIdleHourWithNoAppTokenReadsTheSecretEachLookAndWritesTheReasonRarely(t *testing.T) {
	t.Parallel()
	r, reads, writes := idleHour(t, "", domain.ErrNotFound)
	if reads != 720 || writes > 13 {
		t.Errorf("an idle hour read the secret %d times and wrote the link state %d times, want 720 and at most 13", reads, writes)
	}
	if n := r.fake.Count("apps.connections.open"); n != 0 {
		t.Errorf("Slack was asked %d times for a link with no token, want never", n)
	}
}

// An hour with a token Slack refuses: the token is offered once a minute, and the reason written at most 13 times.
func TestAnHourWithARefusedAppTokenOffersItEachMinuteAndWritesTheReasonRarely(t *testing.T) {
	t.Parallel()
	r, reads, writes := idleHour(t, "xapp-not-the-token", nil)
	if offers := r.fake.Count("apps.connections.open"); reads != 720 || writes > 13 || offers != 61 {
		t.Errorf("an hour read the secret %d times, wrote the link state %d times and offered Slack the token %d times, want 720, at most 13 and 61",
			reads, writes, offers)
	}
}

// slackNote is the sentence Settings draws under the slack-app row, read off the page a person opens.
func (s *slackPair) slackNote(t *testing.T) string {
	t.Helper()
	h, err := web.New(web.Config{UserHeader: "X-User"}, web.Deps{Settings: s.secrets, Links: s.a.db})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/settings/connections", nil)
	req.Header.Set("X-User", "Mia")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Connections answered %d: %.300s", w.Code, w.Body.String())
	}
	m := regexp.MustCompile(`data-note-for="slack-app/value"[^>]*>\s*<td[^>]*>\s*<span class="mo-st-warn">([^<]*)</span>`).FindStringSubmatch(w.Body.String())
	if m == nil {
		return ""
	}
	return m[1]
}

// A slack-app secret sealed under another key than the portal's makes each replica keep that it must be saved again,
// which Settings shows, and saving it again opens the sockets.
func TestASlackAppTokenThatCannotBeReadSaysItMustBeSavedAgain(t *testing.T) {
	t.Parallel()
	s := newSlackPair(t)
	s.run(t)
	other, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed := settings.New(s.a.db, yamlParser{}, other, systemClock{}, nil)
	in := domain.OrgSecretSet{Name: domain.SecretKey(slackAppSecret, domain.FieldValue), Value: slacktest.AppToken, By: kaiPerson}
	if err := sealed.SetSecret(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	s.turn()
	s.ca.reached(t)
	s.cb.reached(t)
	for i, kept := range s.kept {
		if got := kept.last.Load(); got == nil || *got != unreadableWords {
			t.Errorf("replica %d last kept %v for a token the portal cannot open, want %q", i, got, unreadableWords)
		}
	}
	if got := s.slackNote(t); got != unreadableWords {
		t.Errorf("Settings says %q for a token the portal cannot open, want %q", got, unreadableWords)
	}
	if n := s.r.fake.Count("apps.connections.open"); n != 0 {
		t.Errorf("Slack was asked %d times for a link with a token that does not open, want never", n)
	}
	s.save(t, slacktest.AppToken)
	s.turn()
	if !s.r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatalf("%d sockets open once the token was saved again, want both", s.r.fake.Connections())
	}
}
