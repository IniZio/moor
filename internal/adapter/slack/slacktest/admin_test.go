package slacktest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func adminPost(t *testing.T, f *Fake, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(f.URL()+"/_fake/"+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var doc map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&doc)
	return resp.StatusCode, doc
}

func TestAPersonAtATerminalCanSendAMentionAndReadTheLog(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	l := dial(t, f)
	status, doc := adminPost(t, f, "mention", map[string]any{"channel": shop, "user": kai, "text": "fix it", "event_id": "Ev7"})
	if status != http.StatusOK || doc["event_id"] != "Ev7" {
		t.Fatalf("POST /_fake/mention: %d %v, want 200 and the event", status, doc)
	}
	if got := payloadOf(l.read())["event_id"]; got != "Ev7" {
		t.Errorf("the link got event %v, want Ev7", got)
	}
	post(t, f, "reply")
	resp, err := http.Get(f.URL() + "/_fake/messages")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var msgs []Message
	if err := json.NewDecoder(resp.Body).Decode(&msgs); err != nil || len(msgs) != 2 {
		t.Errorf("GET /_fake/messages: %v, %d messages, want the mention and the reply", err, len(msgs))
	}
	if status, _ := adminPost(t, f, "mention", map[string]any{"channel": "C0NONE", "user": kai}); status != http.StatusUnprocessableEntity {
		t.Errorf("a mention in a channel that is not there: %d, want 422", status)
	}
}
