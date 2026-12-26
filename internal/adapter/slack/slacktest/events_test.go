package slacktest

import (
	"strings"
	"testing"
	"time"
)

func payloadOf(env map[string]any) map[string]any { return env["payload"].(map[string]any) }

func TestAMentionIsAnAppMentionEventWithItsDocumentedShape(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	l := dial(t, f)
	root := post(t, f, "root")
	sent, err := f.SendMention(Mention{Channel: shop, User: kai, Text: "shop-web fix the copy", ThreadTS: root})
	if err != nil {
		t.Fatal(err)
	}
	payload := payloadOf(l.read())
	hasKeys(t, "event_callback", payload, callbackKeys)
	ev := sub(t, "event_callback", payload, "event")
	hasKeys(t, "app_mention", ev, mentionKeys)
	if payload["type"] != "event_callback" || payload["team_id"] != Team || payload["event_id"] != sent.EventID || ev["type"] != "app_mention" || ev["user"] != kai || ev["channel"] != shop || ev["thread_ts"] != root {
		t.Errorf("payload %v, want Kai's app_mention in %s, in thread %s", payload, shop, root)
	}
	if text, _ := ev["text"].(string); text != "<@"+BotUserID+"> shop-web fix the copy" {
		t.Errorf("text %q, want the mention first, then the words", text)
	}
	if got, found := f.Message(shop, sent.TS); !found || got.User != kai || got.ThreadTS != root || got.BotID != "" {
		t.Errorf("kept %+v (found %v), want Kai's message in the thread, so a reaction can land on it", got, found)
	}
}

func TestTheBotCanReactToAMention(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	sent, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "hi"})
	if got := errorOf(t, f, "reactions.add", map[string]any{"channel": shop, "timestamp": sent.TS, "name": "eyes"}); got != "" {
		t.Errorf("reacting to the mention: error %q, want ok", got)
	}
}

func TestAnEventNeedsTheScopeThatDeliversIt(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(Channel{ID: "G0PRIV", Name: "secret", Private: true})
	l := dial(t, f)
	f.SetResendAfter(0)
	cases := []struct {
		name   string
		scopes []string
		send   func() (Sent, error)
		want   bool
	}{
		{"a mention without app_mentions:read", []string{"chat:write"}, func() (Sent, error) { return f.SendMention(Mention{Channel: shop, User: kai, Text: "x"}) }, false},
		{"a mention with it", []string{"app_mentions:read"}, func() (Sent, error) { return f.SendMention(Mention{Channel: shop, User: kai, Text: "x"}) }, true},
		{"a message without channels:history", DefaultScopes, func() (Sent, error) { return f.SendMessage(UserMessage{Channel: shop, User: kai, Text: "x"}) }, false},
		{"a message with it", []string{"channels:history"}, func() (Sent, error) { return f.SendMessage(UserMessage{Channel: shop, User: kai, Text: "x"}) }, true},
		{"a private channel's message with only channels:history", []string{"channels:history"}, func() (Sent, error) { return f.SendMessage(UserMessage{Channel: "G0PRIV", User: kai, Text: "x"}) }, false},
		{"a private channel's message with groups:history", []string{"groups:history"}, func() (Sent, error) { return f.SendMessage(UserMessage{Channel: "G0PRIV", User: kai, Text: "x"}) }, true},
	}
	for _, c := range cases {
		f.SetScopes(c.scopes...)
		sent, err := c.send()
		if err != nil || (sent.EnvelopeID != "") != c.want {
			t.Fatalf("%s: sent %+v, %v; want an envelope: %v", c.name, sent, err, c.want)
		}
		if c.want {
			l.read()
		}
	}
	if !l.quiet(50 * time.Millisecond) {
		t.Error("an envelope reached the link for an event the app has no scope for")
	}
}

func TestAMessageEventKeepsItsThreadAndMarksTheBotsOwn(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetScopes("chat:write", "channels:history")
	l := dial(t, f)
	if _, err := f.SendMessage(UserMessage{Channel: shop, User: kai, Text: "thanks", ThreadTS: "1.1"}); err != nil {
		t.Fatal(err)
	}
	ev := sub(t, "message", payloadOf(l.read()), "event")
	if ev["type"] != "message" || ev["user"] != kai || ev["thread_ts"] != "1.1" || ev["channel_type"] != "channel" || ev["bot_id"] != nil {
		t.Errorf("event %v, want Kai's message in the thread", ev)
	}
	post(t, f, "Changed the copy")
	own := sub(t, "message", payloadOf(l.read()), "event")
	if own["user"] != BotUserID || own["bot_id"] != BotID {
		t.Errorf("event %v, want the bot's own post, with the bot's user and bot_id, so the adapter can ignore it", own)
	}
}

func TestAnEditChangesTheStoredMessageAndSendsMessageChanged(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetScopes("channels:history")
	l := dial(t, f)
	sent, _ := f.SendMessage(UserMessage{Channel: shop, User: kai, Text: "teh copy"})
	l.read()
	if _, err := f.SendEdit(shop, sent.TS, "the copy"); err != nil {
		t.Fatal(err)
	}
	ev := sub(t, "message_changed", payloadOf(l.read()), "event")
	changed := sub(t, "message_changed", ev, "message")
	if ev["subtype"] != "message_changed" || ev["hidden"] != true || changed["text"] != "the copy" || changed["ts"] != sent.TS || changed["edited"] == nil {
		t.Errorf("event %v, want message_changed with the new text of the message at %s", ev, sent.TS)
	}
	if got, _ := f.Message(shop, sent.TS); got.Text != "the copy" || got.Edits != 1 {
		t.Errorf("kept %+v, want the new text and one edit", got)
	}
	if _, err := f.SendEdit(shop, "9.9", "x"); err == nil {
		t.Error("editing a message that is not there did not fail")
	}
}

func TestAButtonPressIsAnInteractiveBlockActionsEnvelope(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	l := dial(t, f)
	ts := ok(t, f, "chat.postMessage", map[string]any{"channel": shop, "text": "Which repository?", "blocks": []any{map[string]any{"type": "actions"}}})["ts"].(string)
	if _, err := f.PressButton(Press{User: "U0NONE", Channel: shop, MessageTS: ts}); err == nil {
		t.Error("a press by a user who is not there did not fail")
	}
	if _, err := f.PressButton(Press{User: kai, Channel: shop, MessageTS: "9.9"}); err == nil {
		t.Error("a press on a message that is not there did not fail")
	}
	sent, err := f.PressButton(Press{User: kai, Channel: shop, MessageTS: ts, ActionID: "pick", BlockID: "repos", Value: "shop-web"})
	if err != nil {
		t.Fatal(err)
	}
	env := l.read()
	payload := payloadOf(env)
	hasKeys(t, "block_actions", payload, blockKeys)
	hasKeys(t, "block_actions container", sub(t, "block_actions", payload, "container"), containerKeys)
	action := payload["actions"].([]any)[0].(map[string]any)
	hasKeys(t, "block_actions action", action, blockActKeys)
	if env["type"] != "interactive" || env["envelope_id"] != sent.EnvelopeID || payload["type"] != "block_actions" {
		t.Errorf("envelope %v, want an interactive block_actions", env)
	}
	if sub(t, "p", payload, "user")["id"] != kai || sub(t, "p", payload, "channel")["id"] != shop || sub(t, "p", payload, "container")["message_ts"] != ts || action["value"] != "shop-web" || action["action_id"] != "pick" || action["block_id"] != "repos" {
		t.Errorf("payload %v, want Kai's press of pick in %s on %s", payload, shop, ts)
	}
	if blocks := sub(t, "p", payload, "message")["blocks"]; blocks == nil {
		t.Error("the message of the press has no blocks")
	}
}

func TestADuplicateEventIsANewEnvelopeOfTheSameEvent(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetResendAfter(0)
	l := dial(t, f)
	first, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "x", EventID: "Ev1"})
	second, _ := f.SendMention(Mention{Channel: shop, User: kai, Text: "x", EventID: "Ev1"})
	a, b := l.read(), l.read()
	if first.EnvelopeID == second.EnvelopeID || payloadOf(a)["event_id"] != "Ev1" || payloadOf(b)["event_id"] != "Ev1" {
		t.Errorf("envelopes %v and %v, want two envelopes of event Ev1", a, b)
	}
	if first.TS != second.TS || len(f.Messages()) != 1 {
		t.Errorf("timestamps %s and %s, %d messages kept; want one message, which both name", first.TS, second.TS, len(f.Messages()))
	}
}

func TestAnEventForAChannelOrUserTheFakeLacksFails(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	for name, m := range map[string]Mention{"a channel": {Channel: "C0NONE", User: kai}, "a user": {Channel: shop, User: "U0NONE"}} {
		if _, err := f.SendMention(m); err == nil || !strings.Contains(err.Error(), "no ") {
			t.Errorf("%s the fake lacks: error %v, want one saying so", name, err)
		}
	}
}
