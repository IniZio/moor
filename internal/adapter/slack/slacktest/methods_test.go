package slacktest

import (
	"net/http"
	"strings"
	"testing"
)

func TestAPostKeepsItsThreadAndAnswersAsSlackDoes(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	root := post(t, f, "root")
	doc := ok(t, f, "chat.postMessage", map[string]any{"channel": shop, "thread_ts": root, "text": "Changed the copy", "blocks": []any{map[string]any{"type": "section"}}})
	hasKeys(t, "chat.postMessage", doc, postKeys)
	hasKeys(t, "chat.postMessage message", sub(t, "chat.postMessage", doc, "message"), messageKeys)
	got, found := f.Message(shop, doc["ts"].(string))
	if !found || got.ThreadTS != root || got.Text != "Changed the copy" || got.BotID != BotID || got.Blocks != `[{"type":"section"}]` {
		t.Errorf("kept %+v (found %v), want a bot reply to %s with its text and blocks", got, found, root)
	}
}

func TestAPostIsHeldToSlacksRules(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(Channel{ID: "C0OLD", Archived: true})
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"no channel", map[string]any{"text": "x"}, "missing_argument"},
		{"a channel that is not there", map[string]any{"channel": "C0NONE", "text": "x"}, "channel_not_found"},
		{"nothing to say", map[string]any{"channel": shop}, "no_text"},
		{"markdown beside text", map[string]any{"channel": shop, "text": "x", "markdown_text": "y"}, "markdown_text_conflict"},
		{"markdown past 12000 characters", map[string]any{"channel": shop, "markdown_text": strings.Repeat("x", 12001)}, "msg_too_long"},
		{"markdown at 12000 characters", map[string]any{"channel": shop, "markdown_text": strings.Repeat("x", 12000)}, ""},
		{"blocks that are not an array", map[string]any{"channel": shop, "blocks": "nope"}, "invalid_blocks_format"},
		{"an archived channel", map[string]any{"channel": "C0OLD", "text": "x"}, "is_archived"},
	}
	for _, c := range cases {
		if got := errorOf(t, f, "chat.postMessage", c.body); got != c.want {
			t.Errorf("%s: error %q, want %q", c.name, got, c.want)
		}
	}
	if n := len(f.Messages()); n != 1 {
		t.Errorf("%d messages kept, want only the one that passed", n)
	}
}

func TestAnEditChangesTheStoredMessage(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ts := ok(t, f, "chat.postMessage", map[string]any{"channel": shop, "text": "working", "blocks": []any{map[string]any{"type": "section"}}})["ts"].(string)
	steps := []struct {
		name string
		body map[string]any
		text string
		keep bool
	}{
		{"neither keeps both", map[string]any{}, "working", true},
		{"blocks alone keep the text", map[string]any{"blocks": []any{map[string]any{"type": "divider"}}}, "working", true},
		{"text alone drops the blocks", map[string]any{"text": "done"}, "done", false},
	}
	for i, s := range steps {
		s.body["channel"], s.body["ts"] = shop, ts
		ok(t, f, "chat.update", s.body)
		got, _ := f.Message(shop, ts)
		if got.Text != s.text || (got.Blocks != "") != s.keep || got.Edits != i+1 {
			t.Errorf("%s: kept %+v, want text %q, blocks kept %v and %d edits", s.name, got, s.text, s.keep, i+1)
		}
	}
}

func TestOnlyTheBotsOwnMessagesCanBeEdited(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	sent, err := f.SendMention(Mention{Channel: shop, User: kai, Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"a person's message", map[string]any{"channel": shop, "ts": sent.TS, "text": "x"}, "cant_update_message"},
		{"a message that is not there", map[string]any{"channel": shop, "ts": "1.1", "text": "x"}, "message_not_found"},
		{"no ts", map[string]any{"channel": shop, "text": "x"}, "missing_argument"},
	}
	for _, c := range cases {
		if got := errorOf(t, f, "chat.update", c.body); got != c.want {
			t.Errorf("%s: error %q, want %q", c.name, got, c.want)
		}
	}
	if got, _ := f.Message(shop, sent.TS); got.Edits != 0 {
		t.Errorf("the refused edits changed the message: %+v", got)
	}
}

func TestAReactionIsKeptOncePerUserAndName(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ts := post(t, f, "x")
	steps := []struct{ name, emoji, want string }{
		{"first eyes", "eyes", ""},
		{"eyes again", "eyes", "already_reacted"},
		{"eyes with colons is the same", ":eyes:", "already_reacted"},
		{"another name", "rocket", ""},
		{"a name Slack would not know", "Not An Emoji", "invalid_name"},
	}
	for _, s := range steps {
		got := errorOf(t, f, "reactions.add", map[string]any{"channel": shop, "timestamp": ts, "name": s.emoji})
		if got != s.want {
			t.Errorf("%s: error %q, want %q", s.name, got, s.want)
		}
	}
	if got := f.Reactions(); len(got) != 2 || got[0] != (Reaction{shop, ts, "eyes", BotUserID}) || got[1].Name != "rocket" {
		t.Errorf("kept %+v, want eyes then rocket by the bot", got)
	}
}

func TestAReactionNeedsAMessageToLandOn(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"no name", map[string]any{"channel": shop, "timestamp": "1.1"}, "missing_argument"},
		{"no timestamp", map[string]any{"channel": shop, "name": "eyes"}, "no_item_specified"},
		{"a timestamp that is not one", map[string]any{"channel": shop, "name": "eyes", "timestamp": "soon"}, "bad_timestamp"},
		{"no message there", map[string]any{"channel": shop, "name": "eyes", "timestamp": "1.1"}, "message_not_found"},
	}
	for _, c := range cases {
		if got := errorOf(t, f, "reactions.add", c.body); got != c.want {
			t.Errorf("%s: error %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAnEphemeralIsKeptApartFromTheThread(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(Channel{ID: "C0TEAM", Members: []string{kai}})
	doc := ok(t, f, "chat.postEphemeral", map[string]any{"channel": shop, "user": kai, "text": "Not started: grok needs your own key", "thread_ts": "1.1"})
	if _, found := doc["message_ts"]; !found {
		t.Errorf("answer %v has no message_ts", doc)
	}
	if got := f.Ephemerals(); len(got) != 1 || got[0].User != kai || got[0].ThreadTS != "1.1" || !strings.HasPrefix(got[0].Text, "Not started") {
		t.Errorf("kept %+v, want one ephemeral to Kai in the thread", got)
	}
	if n := len(f.Messages()); n != 0 {
		t.Errorf("%d messages kept, want none: Slack never stores an ephemeral", n)
	}
	if got := errorOf(t, f, "chat.postEphemeral", map[string]any{"channel": "C0TEAM", "user": guest, "text": "x"}); got != "user_not_in_channel" {
		t.Errorf("a user outside the channel: error %q, want user_not_in_channel", got)
	}
	if got := errorOf(t, f, "chat.postEphemeral", map[string]any{"channel": shop, "text": "x"}); got != "missing_argument" {
		t.Errorf("no user: error %q, want missing_argument", got)
	}
}

func TestAMethodWantsItsScope(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetScopes("app_mentions:read", "chat:write")
	cases := []struct{ method, want string }{
		{"chat.postMessage", ""},
		{"reactions.add", "missing_scope"},
		{"users.info", "missing_scope"},
		{"conversations.info", "missing_scope"},
	}
	for _, c := range cases {
		if got := errorOf(t, f, c.method, map[string]any{"channel": shop, "text": "x", "user": kai, "name": "eyes", "timestamp": "1.1"}); got != c.want {
			t.Errorf("%s: error %q, want %q", c.method, got, c.want)
		}
	}
}

func TestTheEnvelopeAndTheTokenChecksAnswerAsSlackDoes(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	body := map[string]any{"channel": shop, "text": "x"}
	cases := []struct {
		name, method, token, want string
	}{
		{"no token", "chat.postMessage", "", "not_authed"},
		{"an unknown token", "chat.postMessage", "xoxb-nope", "invalid_auth"},
		{"an app-level token on a Web API method", "chat.postMessage", AppToken, "not_allowed_token_type"},
		{"a bot token for the link", "apps.connections.open", BotToken, "not_allowed_token_type"},
		{"a method Slack has not got", "chat.nothing", BotToken, "unknown_method"},
		{"a good call", "chat.postMessage", BotToken, ""},
	}
	for _, c := range cases {
		status, _, doc := api(t, f, c.method, c.token, body)
		got, _ := doc["error"].(string)
		if status != http.StatusOK || got != c.want || (c.want == "") != (doc["ok"] == true) {
			t.Errorf("%s: status %d, answer %v, want ok=%v and error %q", c.name, status, doc, c.want == "", c.want)
		}
	}
}

func TestARevokedTokenAnswersTokenRevoked(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.Revoke(AppToken)
	_, _, doc := api(t, f, "apps.connections.open", AppToken, map[string]any{})
	if doc["error"] != "token_revoked" {
		t.Errorf("a revoked app-level token: answer %v, want token_revoked", doc)
	}
	if got := errorOf(t, f, "chat.postMessage", map[string]any{"channel": shop, "text": "x"}); got != "" {
		t.Errorf("the bot token, which was not revoked: error %q, want ok", got)
	}
}

func TestAMissingArgumentNamesIt(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	_, _, doc := api(t, f, "chat.postMessage", BotToken, map[string]any{"text": "x"})
	if doc["error"] != "missing_argument" || doc["arg"] != "channel" {
		t.Errorf("answer %v, want missing_argument naming channel", doc)
	}
}

func TestARequestBodySlackCannotReadIsRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	cases := []struct{ name, contentType, body, want string }{
		{"JSON that is not JSON", "application/json", "{", "invalid_json"},
		{"JSON that is not an object", "application/json", "[1]", "json_not_object"},
		{"plain text", "text/plain", "channel=C0SHOP", "invalid_post_type"},
	}
	for _, c := range cases {
		_, _, doc := send(t, f, request{http.MethodPost, "chat.postMessage", c.contentType, BotToken}, strings.NewReader(c.body))
		if doc["error"] != c.want {
			t.Errorf("%s: answer %v, want %s", c.name, doc, c.want)
		}
	}
}

func TestAFormRequestWorksWithTheTokenInTheBody(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	doc := formCall(t, f, "chat.postMessage", "", map[string][]string{"token": {BotToken}, "channel": {shop}, "text": {"hello"}})
	if doc["ok"] != true || len(f.Messages()) != 1 {
		t.Errorf("a form post with a token field: %v, %d messages, want ok and one message", doc, len(f.Messages()))
	}
	if got := f.Calls()[0]; got.Token != BotToken || got.Str("text") != "hello" || got.Args["token"] != nil {
		t.Errorf("logged %+v, want the token apart from the arguments", got)
	}
}

func TestAFailureAnswersOnceAndDoesNothing(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.FailOnce("chat.postMessage", "internal_error")
	body := map[string]any{"channel": shop, "text": "x"}
	if got := errorOf(t, f, "chat.postMessage", body); got != "internal_error" {
		t.Fatalf("the first post: error %q, want internal_error", got)
	}
	if n := len(f.Messages()); n != 0 {
		t.Errorf("the failed post kept %d messages, want none", n)
	}
	if got := errorOf(t, f, "chat.postMessage", body); got != "" {
		t.Errorf("the second post: error %q, want ok", got)
	}
	if got := errorOf(t, f, "reactions.add", map[string]any{"channel": shop, "name": "eyes", "timestamp": "1.1"}); got == "internal_error" {
		t.Error("a failure for one method answered a call to another")
	}
}

func TestARateLimitAnswers429WithRetryAfter(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.RateLimitOnce("chat.postMessage", 7)
	status, header, doc := api(t, f, "chat.postMessage", BotToken, map[string]any{"channel": shop, "text": "x"})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "7" || doc["error"] != "ratelimited" || doc["ok"] != false {
		t.Errorf("answered %d, Retry-After %q, %v; want 429, 7 and ratelimited", status, header.Get("Retry-After"), doc)
	}
	if status, header, _ := api(t, f, "chat.postMessage", BotToken, map[string]any{"channel": shop, "text": "x"}); status != http.StatusOK || header.Get("Retry-After") != "" {
		t.Errorf("the next post answered %d with Retry-After %q, want 200 and none", status, header.Get("Retry-After"))
	}
}

func TestTheRequestLogCountsEveryCall(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ts := post(t, f, "one")
	post(t, f, "two")
	ok(t, f, "reactions.add", map[string]any{"channel": shop, "timestamp": ts, "name": "eyes"})
	f.FailOnce("reactions.add", "internal_error")
	errorOf(t, f, "reactions.add", map[string]any{"channel": shop, "timestamp": ts, "name": "rocket"})
	errorOf(t, f, "chat.update", map[string]any{"channel": shop})
	if got, want := f.Count("chat.postMessage"), 2; got != want {
		t.Errorf("%d posts counted, want %d", got, want)
	}
	if got, want := f.Count("reactions.add"), 2; got != want {
		t.Errorf("%d reactions counted, want %d, the failed one too", got, want)
	}
	calls := f.CallsTo("reactions.add")
	if calls[0].Str("name") != "eyes" || !calls[0].OK || calls[1].OK || calls[1].Error != "internal_error" || calls[1].Token != BotToken {
		t.Errorf("logged %+v, want the call as made and how it was answered", calls)
	}
	if got := f.Calls(); len(got) != 5 || got[0].Method != "chat.postMessage" || got[4].Method != "chat.update" || got[4].Error != "missing_argument" {
		t.Errorf("the log has %d calls %+v, want the five in order", len(got), got)
	}
}
