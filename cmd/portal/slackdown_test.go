package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/web"
)

const (
	// unreachableWords is what the portal keeps while a replica lost its socket and Slack does not answer it. Another
	// replica may hold a socket then, so the words say no more than that this one cannot reach Slack.
	unreachableWords = "Slack cannot be reached from a moor server, and moor keeps trying"
	// unreadableWords is what it keeps while the slack-app secret holds a value the portal's key does not open.
	unreadableWords = "Slack is not connected: the app-level token saved cannot be read, so someone must save it again"
	connectedWords  = "Slack is connected."
)

// slackDown is a pair whose sockets wait between tries on hand-turned clocks too, so a test decides when each tries
// to open its link again.
type slackDown struct {
	*slackPair
	ba, bb *slackTicks
}

func newSlackDown(t *testing.T) *slackDown {
	t.Helper()
	s := &slackDown{slackPair: newSlackPair(t), ba: newSlackTicks(), bb: newSlackTicks()}
	s.a.front.sock.Wait = s.ba.pause
	s.b.front.sock.Wait = s.bb.pause
	return s
}

func (c *slackTicks) pause(ctx context.Context, d time.Duration) error {
	if c.wait(ctx, d) {
		return nil
	}
	return fmt.Errorf("the backoff: %w", ctx.Err())
}

// unavailable makes the next n tries to open a link answer 503, as Slack does when it is down or out of reach.
func (s *slackDown) unavailable(n int) {
	for range n {
		s.r.fake.Fail("apps.connections.open", slacktest.Failure{Status: http.StatusServiceUnavailable})
	}
}

// slackNote is the sentence Settings draws under the slack-app row, read off the page a person opens, and whether it
// is drawn as a warning.
func (s *slackPair) slackNote(t *testing.T) (note string, warn bool) {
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
	m := regexp.MustCompile(`data-note-for="slack-app/value"[^>]*>\s*<td[^>]*>\s*<span class="([^"]+)">([^<]*)</span>`).FindStringSubmatch(w.Body.String())
	if m == nil {
		return "", false
	}
	return m[2], m[1] == "mo-st-warn"
}

func (s *slackPair) wantNote(t *testing.T, when, want string, warn bool) {
	t.Helper()
	if got, isWarn := s.slackNote(t); got != want || isWarn != warn {
		t.Errorf("%s: Settings says %q (warning %v), want %q (warning %v)", when, got, isWarn, want, warn)
	}
}

// Both sockets drop and Slack answers 503 to each try to open another: the row says Slack cannot be reached, as a
// warning, until a try opens a link again.
func TestLostSocketsSlackCannotReopenSayItCannotBeReachedUntilOneOpens(t *testing.T) {
	t.Parallel()
	s := newSlackDown(t)
	s.run(t)
	s.opens(t)
	s.wantNote(t, "both sockets open", connectedWords, false)
	s.unavailable(2)
	s.r.fake.Disconnect("refresh_requested")
	s.ba.reached(t)
	s.bb.reached(t)
	s.ba.tick <- struct{}{}
	s.bb.tick <- struct{}{}
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == unreachableWords }); got != unreachableWords {
		t.Fatalf("the row says %q once no socket could be opened again, want %q", got, unreachableWords)
	}
	s.ba.reached(t)
	s.bb.reached(t)
	s.wantNote(t, "no socket", unreachableWords, true)
	s.ba.tick <- struct{}{}
	s.bb.tick <- struct{}{}
	if !s.r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatalf("%d sockets open once Slack answered again, want both", s.r.fake.Connections())
	}
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == "" }); got != "" {
		t.Fatalf("the row says %q once the sockets opened again, want nothing", got)
	}
	s.wantNote(t, "sockets open again", connectedWords, false)
}

// One replica opens its socket again and the other cannot: the one that cannot keeps saying so, in words that stay
// true while the other holds a socket, and does not claim Slack is connected or not.
func TestASlackReplicaThatCannotReopenItsSocketSaysSoWhileAnotherHoldsOne(t *testing.T) {
	t.Parallel()
	s := newSlackDown(t)
	s.run(t)
	s.opens(t)
	s.r.fake.Disconnect("refresh_requested")
	s.ba.reached(t)
	s.bb.reached(t)
	if !s.r.fake.WaitConnections(0, 5*time.Second) {
		t.Fatalf("%d sockets open after Slack closed them all", s.r.fake.Connections())
	}
	s.ba.tick <- struct{}{}
	if !s.r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatalf("%d sockets open, want the first replica's", s.r.fake.Connections())
	}
	s.unavailable(2)
	s.bb.tick <- struct{}{}
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == unreachableWords }); got != unreachableWords {
		t.Fatalf("the row says %q while one replica cannot reach Slack, want %q", got, unreachableWords)
	}
	s.bb.reached(t)
	s.bb.tick <- struct{}{}
	s.bb.reached(t)
	if n := s.r.fake.Connections(); n != 1 {
		t.Fatalf("%d sockets open, want the first replica's still", n)
	}
	s.wantNote(t, "one socket of two", unreachableWords, true)
}

// A slack-app secret sealed under another key than the portal's says it must be saved again, never that Slack is
// connecting, and saving it again opens the sockets.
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
	if got := waitLink(t, s.a.db, func(reason string) bool { return reason == unreadableWords }); got != unreadableWords {
		t.Fatalf("the row says %q for a token the portal cannot open, want %q", got, unreadableWords)
	}
	s.wantNote(t, "token cannot be read", unreadableWords, true)
	s.ca.reached(t)
	s.cb.reached(t)
	s.save(t, slacktest.AppToken)
	s.turn()
	if !s.r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatalf("%d sockets open once the token was saved again, want both", s.r.fake.Connections())
	}
}
