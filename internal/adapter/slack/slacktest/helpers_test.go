package slacktest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const (
	shop  = "C0SHOP"
	kai   = "U0KAI"
	guest = "U0GUEST"
)

// newFake is a workspace with the channel #shop, Kai with an email and a guest with none.
func newFake(t *testing.T) *Fake {
	t.Helper()
	f := NewForTest(t)
	f.AddChannel(Channel{ID: shop, Name: "shop"})
	f.AddUser(User{ID: kai, Name: "kai", RealName: "Kai Chan", Email: "kai@example.com"})
	f.AddUser(User{ID: guest, Name: "gus", Guest: true})
	return f
}

// api makes a JSON request to a method as the adapter would, with the token as a bearer, and reads the answer.
func api(t *testing.T, f *Fake, method, token string, body any) (int, http.Header, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return send(t, f, request{http.MethodPost, method, "application/json; charset=utf-8", token}, bytes.NewReader(raw))
}

// request is how a call is made: the HTTP verb, the Slack method, the content type and the bearer token.
type request struct{ verb, method, contentType, token string }

func send(t *testing.T, f *Fake, r request, body io.Reader) (int, http.Header, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(r.verb, f.API()+r.method, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", r.contentType)
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var doc map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&doc)
	return resp.StatusCode, resp.Header, doc
}

// ok calls a method with the bot token and fails the test unless it answered ok.
func ok(t *testing.T, f *Fake, method string, body any) map[string]any {
	t.Helper()
	_, _, doc := api(t, f, method, BotToken, body)
	if doc["ok"] != true {
		t.Fatalf("%s answered %v, want ok", method, doc)
	}
	return doc
}

// errorOf calls a method with the bot token and gives the error code it answered, empty for ok.
func errorOf(t *testing.T, f *Fake, method string, body any) string {
	t.Helper()
	_, _, doc := api(t, f, method, BotToken, body)
	s, _ := doc["error"].(string)
	return s
}

func post(t *testing.T, f *Fake, text string) string {
	t.Helper()
	return ok(t, f, "chat.postMessage", map[string]any{"channel": shop, "text": text})["ts"].(string)
}

// link is a Socket Mode connection of the app, as the adapter would open it.
type link struct {
	t  *testing.T
	ws *websocket.Conn
}

// dial opens a connection through apps.connections.open and reads its hello.
func dial(t *testing.T, f *Fake) *link {
	t.Helper()
	_, _, doc := api(t, f, "apps.connections.open", AppToken, map[string]any{})
	raw, _ := doc["url"].(string)
	if raw == "" {
		t.Fatalf("apps.connections.open answered %v, want a url", doc)
	}
	return dialURL(t, raw)
}

func dialURL(t *testing.T, raw string) *link {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, raw, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", raw, err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	l := &link{t: t, ws: ws}
	if hello := l.read(); hello["type"] != "hello" {
		t.Fatalf("first message %v, want hello", hello)
	}
	return l
}

// read waits for the next message and returns it as an object.
func (l *link) read() map[string]any {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := l.ws.Read(ctx)
	if err != nil {
		l.t.Fatalf("read: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		l.t.Fatalf("read %s: %v", data, err)
	}
	return doc
}

// quiet tells whether nothing arrives within d.
func (l *link) quiet(d time.Duration) bool {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	_, _, err := l.ws.Read(ctx)
	return err != nil
}

func (l *link) ack(envelopeID string) {
	l.t.Helper()
	msg, _ := json.Marshal(map[string]any{"envelope_id": envelopeID})
	if err := l.ws.Write(context.Background(), websocket.MessageText, msg); err != nil {
		l.t.Fatalf("ack: %v", err)
	}
}

// formCall makes a form-encoded request, as a client that does not send JSON would.
func formCall(t *testing.T, f *Fake, method, token string, values url.Values) map[string]any {
	t.Helper()
	_, _, doc := send(t, f, request{http.MethodPost, method, "application/x-www-form-urlencoded", token}, strings.NewReader(values.Encode()))
	return doc
}
