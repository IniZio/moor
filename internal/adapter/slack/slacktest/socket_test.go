package slacktest

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTheLinkOpensWithAnAppLevelTokenAndSaysHello(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	_, _, doc := api(t, f, "apps.connections.open", AppToken, map[string]any{})
	raw, _ := doc["url"].(string)
	if doc["ok"] != true || !strings.Contains(raw, "/link/?ticket=") || !strings.Contains(raw, "app_id="+AppID) {
		t.Fatalf("apps.connections.open answered %v, want a link url with a ticket and the app id", doc)
	}
	dialURL(t, raw)
	if !f.WaitConnections(1, 2*time.Second) {
		t.Fatal("no connection open")
	}
}

func TestHelloHasItsDocumentedShape(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	_, _, doc := api(t, f, "apps.connections.open", AppToken, map[string]any{})
	l := &link{t: t}
	l.ws = dialRaw(t, doc["url"].(string))
	hello := l.read()
	hasKeys(t, "hello", hello, helloKeys)
	hasKeys(t, "hello debug_info", sub(t, "hello", hello, "debug_info"), []string{"approximate_connection_time"})
	if sub(t, "hello", hello, "connection_info")["app_id"] != AppID || hello["num_connections"] != float64(1) {
		t.Errorf("hello %v, want the app id and one connection", hello)
	}
}

func TestATicketOpensOneLinkAndAForgedOneNone(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	_, _, doc := api(t, f, "apps.connections.open", AppToken, map[string]any{})
	raw := doc["url"].(string)
	dialURL(t, raw)
	forged := strings.Replace(raw, "ticket=", "ticket=x", 1)
	for name, u := range map[string]string{"a used ticket": raw, "a forged ticket": forged, "no ticket": "ws" + strings.TrimPrefix(f.URL(), "http") + "/link/"} {
		if ws, _, err := dialTry(u); err == nil {
			_ = ws.CloseNow()
			t.Errorf("%s opened a link, want it refused", name)
		}
	}
	if !f.WaitConnections(1, time.Second) {
		t.Errorf("%d connections open, want only the first", f.Connections())
	}
	if u, _ := url.Parse(raw); u.Query().Get("ticket") == "" {
		t.Errorf("url %s has no ticket", raw)
	}
}

func TestAnEnvelopeHasItsDocumentedShapeAndAnAckSettlesIt(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	l := dial(t, f)
	sent, err := f.SendMention(Mention{Channel: shop, User: kai, Text: "fix it"})
	if err != nil {
		t.Fatal(err)
	}
	env := l.read()
	hasKeys(t, "envelope", env, envelopeKeys)
	if env["envelope_id"] != sent.EnvelopeID || env["type"] != "events_api" || env["accepts_response_payload"] != false {
		t.Fatalf("envelope %v, want %s of type events_api", env, sent.EnvelopeID)
	}
	if got := f.Unacked(); len(got) != 1 {
		t.Errorf("unacked %v, want the one", got)
	}
	l.ack(sent.EnvelopeID)
	if !waitFor(2*time.Second, func() bool { return len(f.Acks()) == 1 && len(f.Unacked()) == 0 }) {
		t.Fatalf("acks %v, unacked %v, want one ack and none unacked", f.Acks(), f.Unacked())
	}
	if got := f.Acks()[0]; got.EnvelopeID != sent.EnvelopeID || got.Conn != 1 {
		t.Errorf("ack %+v, want the envelope's, from connection 1", got)
	}
}

func TestAnUnackedEnvelopeIsSentAgain(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(30 * time.Millisecond)
	l := dial(t, f)
	sent, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "fix it"})
	first, second := l.read(), l.read()
	if first["envelope_id"] != sent.EnvelopeID || second["envelope_id"] != sent.EnvelopeID {
		t.Fatalf("got %v then %v, want the same envelope twice", first, second)
	}
	l.ack(sent.EnvelopeID)
	if !waitFor(2*time.Second, func() bool { return len(f.Unacked()) == 0 }) {
		t.Fatal("the ack did not settle the envelope")
	}
	time.Sleep(100 * time.Millisecond)
	if got := len(f.Deliveries()); got < 2 {
		t.Fatalf("%d deliveries, want at least the two read", got)
	}
	n := len(f.Deliveries())
	time.Sleep(100 * time.Millisecond)
	if after := len(f.Deliveries()); after != n {
		t.Errorf("%d deliveries after the ack settled, was %d: an acked envelope was sent again", after, n)
	}
}

func TestEachEnvelopeGoesToOneConnection(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(0)
	a, b := dial(t, f), dial(t, f)
	var want []string
	for range 4 {
		sent, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "x"})
		want = append(want, sent.EnvelopeID)
	}
	seen := map[string]int{}
	for _, l := range []*link{a, b} {
		for range 2 {
			seen[l.read()["envelope_id"].(string)]++
		}
	}
	for _, id := range want {
		if seen[id] != 1 {
			t.Errorf("envelope %s was read %d times, want once", id, seen[id])
		}
	}
	if !a.quiet(50*time.Millisecond) || !b.quiet(50*time.Millisecond) {
		t.Error("a connection got an envelope more than once")
	}
}

func TestAnUnackedEnvelopeMovesToAnotherConnection(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	a, b := dial(t, f), dial(t, f)
	f.SetResendAfter(30 * time.Millisecond)
	sent, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "x"})
	if first := a.read(); first["envelope_id"] != sent.EnvelopeID {
		t.Fatalf("connection 1 got %v first", first)
	}
	if again := b.read(); again["envelope_id"] != sent.EnvelopeID {
		t.Fatalf("connection 2 got %v, want the resent envelope", again)
	}
	b.ack(sent.EnvelopeID)
	conns := map[int]bool{}
	for _, d := range f.Deliveries() {
		conns[d.Conn] = true
	}
	if len(conns) != 2 {
		t.Errorf("deliveries %v went to %d connections, want both", f.Deliveries(), len(conns))
	}
}

func TestADisconnectIsToldAndClosesTheLink(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	l := dial(t, f)
	f.Disconnect("refresh_requested")
	msg := l.read()
	if msg["type"] != "disconnect" || msg["reason"] != "refresh_requested" {
		t.Errorf("got %v, want a disconnect with the reason", msg)
	}
	if _, _, err := l.ws.Read(context.Background()); err == nil {
		t.Error("the link stayed open after the disconnect")
	}
	if !f.WaitConnections(0, 2*time.Second) {
		t.Errorf("%d connections open after a disconnect", f.Connections())
	}
}

func TestAnEnvelopeSentWithNoConnectionWaitsForOne(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(30 * time.Millisecond)
	sent, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "x"})
	l := dial(t, f)
	if got := l.read(); got["envelope_id"] != sent.EnvelopeID {
		t.Errorf("got %v, want the envelope sent before the link opened", got)
	}
}

func TestRedeliverSendsTheSameEnvelopeAgain(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(0)
	l := dial(t, f)
	sent, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "x"})
	first := l.read()
	l.ack(sent.EnvelopeID)
	if err := f.Redeliver(sent.EnvelopeID); err != nil {
		t.Fatal(err)
	}
	if again := l.read(); again["envelope_id"] != first["envelope_id"] {
		t.Errorf("redelivered %v, want the envelope %v", again, first["envelope_id"])
	}
	if err := f.Redeliver("nope"); err == nil {
		t.Error("redelivering an envelope never sent did not fail")
	}
}
