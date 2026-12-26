package slack_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	shop = "C0SHOP"
	kai  = "U0KAI"
)

// newFake is a workspace with the channel #shop and Kai, who has an email.
func newFake(t *testing.T) *slacktest.Fake {
	t.Helper()
	f := slacktest.NewForTest(t)
	f.AddChannel(slacktest.Channel{ID: shop, Name: "shop"})
	f.AddUser(slacktest.User{ID: kai, Name: "kai", RealName: "Kai Chan", Email: "kai@example.com"})
	return f
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// waits stands in for the socket's sleep between tries: it records the delay asked for and returns at once, so a test
// reads the schedule without waiting it out. stopAfter, when set, cancels the socket after that many waits.
type waits struct {
	mu        sync.Mutex
	delays    []time.Duration
	stopAfter int
	stop      context.CancelFunc
}

func (w *waits) wait(ctx context.Context, d time.Duration) error {
	w.mu.Lock()
	w.delays = append(w.delays, d)
	if w.stopAfter > 0 && len(w.delays) >= w.stopAfter && w.stop != nil {
		w.stop()
	}
	w.mu.Unlock()
	if ctx.Err() != nil {
		return fmt.Errorf("canceled: %w", ctx.Err())
	}
	return nil
}

func (w *waits) asked() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]time.Duration(nil), w.delays...)
}

var bounds = slack.Backoff{Min: 10 * time.Millisecond, Max: 80 * time.Millisecond}

// socketOn is a socket of the fake workspace with the app-level token.
func socketOn(f *slacktest.Fake, w *waits, handle func(context.Context, slack.Envelope)) *slack.Socket {
	return &slack.Socket{
		API: f.API(), Token: func(context.Context) (string, error) { return slacktest.AppToken, nil },
		Handle: handle, Backoff: bounds, Wait: w.wait,
	}
}

// run starts the socket and stops it when the test ends. The channel gets what Run returned.
func run(t *testing.T, s *slack.Socket) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- s.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the socket did not stop when its context ended")
		}
	})
	return cancel, done
}

func ignore(context.Context, slack.Envelope) {}

func TestTheLinkOpensWithTheAppLevelTokenAndSaysHello(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	run(t, socketOn(f, &waits{}, ignore))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("the socket opened no link")
	}
	calls := f.CallsTo("apps.connections.open")
	if len(calls) != 1 || calls[0].Token != slacktest.AppToken || !calls[0].OK {
		t.Errorf("apps.connections.open calls %+v, want one with the app-level token", calls)
	}
}

func TestAnEnvelopeIsAckedByItsIDWhileTheWorkIsStillRunning(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	started, release := make(chan slack.Envelope, 1), make(chan struct{})
	t.Cleanup(func() { close(release) })
	run(t, socketOn(f, &waits{}, func(ctx context.Context, env slack.Envelope) {
		started <- env
		select {
		case <-release:
		case <-ctx.Done():
		}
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
	eventually(t, "the ack while the work still runs", func() bool { return len(f.Acks()) == 1 })
	if got := f.Acks()[0]; got.EnvelopeID != sent.EnvelopeID {
		t.Errorf("acked %+v, want %s", got, sent.EnvelopeID)
	}
}

func TestEveryEnvelopeIsAckedAndWorkedInTheOrderItCame(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	var mu sync.Mutex
	var got []string
	run(t, socketOn(f, &waits{}, func(_ context.Context, env slack.Envelope) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, env.ID)
	}))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	var want []string
	for range 5 {
		sent, _ := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "x"})
		want = append(want, sent.EnvelopeID)
	}
	eventually(t, "five acks", func() bool { return len(f.Acks()) == 5 && len(f.Unacked()) == 0 })
	eventually(t, "five works", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 5 })
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("worked %v, want %v", got, want)
	}
}

func TestAnInteractiveEnvelopeIsAckedToo(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	seen := make(chan slack.Envelope, 1)
	run(t, socketOn(f, &waits{}, func(_ context.Context, env slack.Envelope) { seen <- env }))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	root, err := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	<-seen
	sent, err := f.PressButton(slacktest.Press{User: kai, Channel: shop, MessageTS: root.TS, ActionID: slack.PickAction, Value: "github.com/oursky/shop-web"})
	if err != nil {
		t.Fatal(err)
	}
	if env := <-seen; env.ID != sent.EnvelopeID || env.Type != "interactive" {
		t.Errorf("got %+v, want the interactive envelope %s", env, sent.EnvelopeID)
	}
	eventually(t, "both acks", func() bool { return len(f.Acks()) == 2 })
}

func TestADisconnectMessageReconnectsThroughAFreshLinkAddress(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	w := &waits{}
	run(t, socketOn(f, w, ignore))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	for _, reason := range []string{"refresh_requested", "warning"} {
		before := f.Count("apps.connections.open")
		f.Disconnect(reason)
		eventually(t, "a new link after "+reason, func() bool { return f.Count("apps.connections.open") == before+1 && f.Connections() == 1 })
	}
	if got := w.asked(); len(got) != 2 || got[0] != bounds.Min || got[1] != bounds.Min {
		t.Errorf("waited %v, want the first delay each time: a link that said hello starts the schedule again", got)
	}
}

// dropper is a Slack whose link takes a socket and cuts it with no word, as a network does. Hello says whether it
// greets first.
func dropper(t *testing.T, hello bool) (api string, opened func() int) {
	t.Helper()
	var mu sync.Mutex
	count := 0
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/api/apps.connections.open", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"url":"ws` + strings.TrimPrefix(srv.URL, "http") + `/link/"}`))
	})
	mux.HandleFunc("/link/", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		mu.Lock()
		count++
		mu.Unlock()
		if hello {
			_ = ws.Write(r.Context(), websocket.MessageText, []byte(`{"type":"hello","num_connections":1}`))
		}
		_ = ws.CloseNow()
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/api/", func() int { mu.Lock(); defer mu.Unlock(); return count }
}

// This Slack opens a link, greets it, tells it to disconnect and then leaves it open, as Slack does with a warning
// ahead of the close.
func TestADisconnectMessageReconnectsEvenWhileTheLinkStaysOpen(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	links := 0
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/api/apps.connections.open", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"url":"ws` + strings.TrimPrefix(srv.URL, "http") + `/link/"}`))
	})
	mux.HandleFunc("/link/", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		mu.Lock()
		links++
		mu.Unlock()
		_ = ws.Write(r.Context(), websocket.MessageText, []byte(`{"type":"hello","num_connections":1}`))
		_ = ws.Write(r.Context(), websocket.MessageText, []byte(`{"type":"disconnect","reason":"warning"}`))
		_, _, _ = ws.Read(r.Context())
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s := &slack.Socket{API: srv.URL + "/api/", Token: func(context.Context) (string, error) { return slacktest.AppToken, nil }, Handle: ignore, Backoff: bounds, Wait: (&waits{}).wait}
	run(t, s)
	eventually(t, "a second link after the disconnect message", func() bool { mu.Lock(); defer mu.Unlock(); return links >= 2 })
}

func TestADroppedLinkReconnectsWithABackoffThatGrowsToItsBound(t *testing.T) {
	t.Parallel()
	api, opened := dropper(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &waits{stopAfter: 6, stop: cancel}
	s := &slack.Socket{API: api, Token: func(context.Context) (string, error) { return slacktest.AppToken, nil }, Handle: ignore, Backoff: bounds, Wait: w.wait}
	if err := s.Run(ctx); err != nil {
		t.Fatalf("Run = %v, want nil once its context ended", err)
	}
	ms := time.Millisecond
	want := []time.Duration{10 * ms, 20 * ms, 40 * ms, 80 * ms, 80 * ms, 80 * ms}
	if got := w.asked(); !equalDurations(got, want) {
		t.Errorf("waited %v, want %v: doubling, then held at the bound", got, want)
	}
	if opened() < 6 {
		t.Errorf("%d links opened, want one per try", opened())
	}
}

func TestALinkThatSaysHelloThenDropsNeverSpinsWithNoWait(t *testing.T) {
	t.Parallel()
	api, _ := dropper(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &waits{stopAfter: 4, stop: cancel}
	s := &slack.Socket{API: api, Token: func(context.Context) (string, error) { return slacktest.AppToken, nil }, Handle: ignore, Backoff: bounds, Wait: w.wait}
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	for i, d := range w.asked() {
		if d < bounds.Min {
			t.Errorf("wait %d was %v, want at least %v", i, d, bounds.Min)
		}
	}
}

func equalDurations(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestATokenSlackRefusesStopsWithAnErrorAPersonCanRead(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(*slacktest.Fake)
		token string
		want  string
	}{
		{"a revoked token", func(f *slacktest.Fake) { f.Revoke(slacktest.AppToken) }, slacktest.AppToken, "revoked"},
		{"a token Slack does not know", func(*slacktest.Fake) {}, "xapp-wrong", "not valid"},
		{"the bot token in place of the app-level one", func(*slacktest.Fake) {}, slacktest.BotToken, "xapp-"},
		{"an app-level token without connections:write", func(f *slacktest.Fake) { f.SetAppScopes() }, slacktest.AppToken, "connections:write"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			c.setup(f)
			w := &waits{}
			s := socketOn(f, w, ignore)
			s.Token = func(context.Context) (string, error) { return c.token, nil }
			wantRefusal(t, runToItsEnd(t, s), c.want)
			if n := f.Count("apps.connections.open"); n != 1 {
				t.Errorf("%d tries, want the refusal to be the only one", n)
			}
			if len(w.asked()) != 0 {
				t.Errorf("waited %v after a refusal, want it to stop and not wait to retry", w.asked())
			}
		})
	}
}

func wantRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	if err == nil || !strings.Contains(domain.SourceReason(err), reason) {
		t.Fatalf("Run = %v (reason %q), want an error whose reason says %q", err, domain.SourceReason(err), reason)
	}
}

// runToItsEnd runs a socket that should stop of itself, and fails the test when it keeps going.
func runToItsEnd(t *testing.T, s *slack.Socket) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.Run(context.Background()) }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Run kept trying, want it to stop")
		return nil
	}
}

func TestAMissingAppLevelTokenStopsWithAnErrorAPersonCanRead(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	s := socketOn(f, &waits{}, ignore)
	s.Token = func(context.Context) (string, error) { return "", domain.ErrNotFound }
	wantRefusal(t, runToItsEnd(t, s), "no app-level token")
	if f.Count("apps.connections.open") != 0 {
		t.Error("the socket called Slack with no token")
	}
}

func TestSlackTroubleIsRetriedWithABoundedBackoffAndRateLimitsAreHonoured(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.FailOnce("apps.connections.open", "internal_error")
	f.FailOnce("apps.connections.open", "service_unavailable")
	f.RateLimitOnce("apps.connections.open", 2)
	f.Fail("apps.connections.open", slacktest.Failure{Error: "fatal_error", Status: http.StatusBadGateway})
	w := &waits{}
	run(t, socketOn(f, w, ignore))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatalf("no link after the failures; waited %v", w.asked())
	}
	ms := time.Millisecond
	want := []time.Duration{10 * ms, 20 * ms, 2 * time.Second, 80 * ms}
	if got := w.asked(); !equalDurations(got, want) {
		t.Errorf("waited %v, want %v: the backoff, then Slack's Retry-After, then the backoff again", got, want)
	}
}

func TestACanceledContextClosesTheLinkAndTheRunnerReturns(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	busy := make(chan struct{}, 1)
	var returned atomic.Bool
	cancel, done := run(t, socketOn(f, &waits{}, func(ctx context.Context, _ slack.Envelope) {
		busy <- struct{}{}
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		returned.Store(true)
	}))
	if !f.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	if _, err := f.SendMention(slacktest.Mention{Channel: shop, User: kai, Text: "x"}); err != nil {
		t.Fatal(err)
	}
	<-busy
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v, want nil once its context ended", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context was canceled, with work running")
	}
	if !returned.Load() {
		t.Error("Run returned while its worker was still running, which leaves a goroutine behind")
	}
	if !f.WaitConnections(0, 5*time.Second) {
		t.Errorf("%d links open after Run returned, want it to have closed its link", f.Connections())
	}
}

func TestACanceledContextWhileWaitingToReconnectReturns(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.FailOnce("apps.connections.open", "internal_error")
	s := socketOn(f, &waits{}, ignore)
	s.Wait = nil
	s.Backoff = slack.Backoff{Min: time.Hour, Max: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	eventually(t, "the failed try", func() bool { return f.Count("apps.connections.open") == 1 })
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Run = %v, want nil or the cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run kept sleeping through its context's end")
	}
}

func TestTheBackoffDoublesFromItsMinimumAndStopsAtItsMaximum(t *testing.T) {
	t.Parallel()
	b := slack.Backoff{Min: time.Second, Max: 10 * time.Second}
	want := []time.Duration{1, 2, 4, 8, 10, 10, 10}
	for attempt, w := range want {
		if got := b.Delay(attempt); got != w*time.Second {
			t.Errorf("Delay(%d) = %v, want %v", attempt, got, w*time.Second)
		}
	}
	if got := b.Delay(200); got != 10*time.Second {
		t.Errorf("Delay(200) = %v, want it held at the bound, with no overflow", got)
	}
	if got := (slack.Backoff{}).Delay(0); got <= 0 {
		t.Errorf("a zero Backoff waits %v, want a default that waits", got)
	}
}
