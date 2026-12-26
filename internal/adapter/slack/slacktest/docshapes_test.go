package slacktest

import (
	"slices"
	"testing"
)

// The keys below are what Slack's documentation shows in its examples: users.info
// (https://docs.slack.dev/reference/methods/users.info), conversations.info
// (https://docs.slack.dev/reference/methods/conversations.info), chat.postMessage
// (https://docs.slack.dev/reference/methods/chat.postMessage), the app_mention event
// (https://docs.slack.dev/reference/events/app_mention), the block_actions payload
// (https://docs.slack.dev/reference/interaction-payloads/block_actions-payload) and Socket Mode
// (https://docs.slack.dev/apis/events-api/using-socket-mode). They are the test's oracle, so the fake is held to the
// documented shape and not to what it happens to emit.
var (
	userKeys    = []string{"id", "team_id", "name", "deleted", "color", "real_name", "tz", "tz_label", "tz_offset", "profile", "is_admin", "is_owner", "is_primary_owner", "is_restricted", "is_ultra_restricted", "is_bot", "updated", "is_app_user", "has_2fa"}
	profileKeys = []string{"avatar_hash", "status_text", "status_emoji", "real_name", "display_name", "real_name_normalized", "display_name_normalized", "image_original", "image_24", "image_32", "image_48", "image_72", "image_192", "image_512", "team"}

	channelKeys = []string{"id", "name", "name_normalized", "created", "updated", "creator", "is_channel", "is_group", "is_im", "is_mpim", "is_private", "is_archived", "is_general", "is_frozen", "unlinked", "is_shared", "is_ext_shared", "is_org_shared", "is_pending_ext_shared", "pending_shared", "pending_connected_team_ids", "shared_team_ids", "context_team_id", "parent_conversation", "topic", "purpose", "previous_names"}

	postKeys    = []string{"ok", "channel", "ts", "message"}
	messageKeys = []string{"type", "text", "ts", "bot_id"}

	envelopeKeys  = []string{"payload", "envelope_id", "type", "accepts_response_payload"}
	helloKeys     = []string{"type", "connection_info", "num_connections", "debug_info"}
	callbackKeys  = []string{"token", "team_id", "api_app_id", "event", "type", "event_id", "event_time", "authorizations"}
	mentionKeys   = []string{"type", "user", "text", "ts", "channel", "event_ts"}
	blockKeys     = []string{"type", "team", "user", "api_app_id", "token", "container", "trigger_id", "channel", "message", "response_url", "actions"}
	blockActKeys  = []string{"action_id", "block_id", "value", "type", "action_ts"}
	containerKeys = []string{"type", "message_ts", "channel_id", "is_ephemeral"}
)

func hasKeys(t *testing.T, name string, doc map[string]any, keys []string) {
	t.Helper()
	for _, k := range keys {
		if _, ok := doc[k]; !ok {
			t.Errorf("%s has no %q, which Slack's documentation shows; it has %v", name, k, keysOf(doc))
		}
	}
}

func keysOf(doc map[string]any) []string {
	out := make([]string, 0, len(doc))
	for k := range doc {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func sub(t *testing.T, name string, doc map[string]any, key string) map[string]any {
	t.Helper()
	o, ok := doc[key].(map[string]any)
	if !ok {
		t.Fatalf("%s.%s = %v, want an object", name, key, doc[key])
	}
	return o
}
