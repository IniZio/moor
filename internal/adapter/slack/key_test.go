package slack_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

// pressOf is a block_actions envelope of the trigger, pressing the button action in #shop.
func pressOf(envelope, trigger, actionID string) slack.Envelope {
	payload, _ := json.Marshal(map[string]any{
		"type": "block_actions", "trigger_id": trigger, "team": map[string]any{"id": slacktest.Team},
		"user": map[string]any{"id": kai, "team_id": slacktest.Team}, "channel": map[string]any{"id": shop},
		"container": map[string]any{"message_ts": rootTS, "channel_id": shop},
		"actions":   []any{map[string]any{"action_id": actionID, "value": "github.com/oursky/shop-web"}},
	})
	return slack.Envelope{ID: envelope, Type: "interactive", Payload: payload}
}

func TestTheKeyStoredBeforeAnyLookupIsTheKeyTheReadingHas(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	r := readerOn(f, settings())
	resent := callback("EvONE", mentionOf("shop-web fix it"))
	resent.ID = "envelope-resent"
	cases := []struct {
		name string
		env  slack.Envelope
		want string
	}{
		{"a mention is keyed by its event", callback("EvONE", mentionOf("shop-web fix it")), "EvONE"},
		{"a resend in a new envelope keeps the event's key", resent, "EvONE"},
		{"an event moor does not read is keyed by its event too", callback("EvJOIN", map[string]any{"type": "member_joined_channel", "user": kai, "channel": shop}), "EvJOIN"},
		{"a press of the pick is keyed by its trigger", pressOf("envelope-p1", "TR1", slack.PickAction), "pick:TR1"},
		{"a press of another button is keyed by its trigger", pressOf("envelope-p2", "TR2", "other"), "pick:TR2"},
		{"a slash command is keyed by its envelope", slack.Envelope{ID: "envelope-cmd", Type: "slash_commands", Payload: json.RawMessage(`{}`)}, "envelope-cmd"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := slack.Key(c.env); got != c.want {
				t.Errorf("Key = %q, want %q", got, c.want)
			}
			in, err := r.Read(context.Background(), c.env)
			if err != nil {
				t.Fatal(err)
			}
			if in.DeliveryID != c.want {
				t.Errorf("Read keyed it %q, want the stored key %q", in.DeliveryID, c.want)
			}
		})
	}
}

func TestAPrivateChannelTheBotWasInvitedToTakesRequests(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(slacktest.Channel{ID: "G0PRIV", Name: "secret-shop", Private: true, Members: []string{kai, slacktest.BotUserID}})
	ev := mentionOf("shop-web fix it")
	ev["channel"] = "G0PRIV"
	s := mustSaid(t, readerOn(f, settings()), callback("EvPRIV", ev))
	if s.Refused != "" || s.By != "kai@example.com" || s.Named == nil {
		t.Errorf("said %+v, want Kai's request in the private channel taken, as in a public one", s)
	}
}
