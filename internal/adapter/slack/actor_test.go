package slack_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// acted is what moor took from one act: the person it reads, empty when it takes nothing, and why, where the reading
// says why.
type acted struct {
	by  domain.Person
	why string
}

// entries are the four ways a Slack person acts, each read as the reader reads it: a mention, a line in a task's
// thread, a pick of a repository and a press of a proposal's button. A pick says no why: its person is empty.
var entries = map[string]func(t *testing.T, r *slack.Reader, user, userTeam string) acted{
	"a mention": func(t *testing.T, r *slack.Reader, user, _ string) acted {
		ev := mentionOf("shop-web fix it")
		ev["user"] = user
		s := mustSaid(t, r, callback("Ev1", ev))
		return acted{s.By, s.Refused}
	},
	"a said line": func(t *testing.T, r *slack.Reader, user, _ string) acted {
		ev := mentionOf("also the footer")
		ev["user"], ev["ts"], ev["thread_ts"] = user, "1800000000.000200", rootTS
		s := mustSaid(t, r, callback("Ev2", ev))
		return acted{s.By, s.Refused}
	},
	"a pick": func(t *testing.T, r *slack.Reader, user, userTeam string) acted {
		in := mustRead(t, r, actPress(user, userTeam, slack.PickAction+":0", "github.com/oursky/shop-web"))
		if in.Pick == nil {
			t.Fatalf("read %+v, want a pick", in)
		}
		return acted{in.Pick.By, ""}
	},
	"a decide press": func(t *testing.T, r *slack.Reader, user, userTeam string) acted {
		d, ok, err := r.ReadDecide(context.Background(), actPress(user, userTeam, slack.DecideAction+":apply", "41/7/Apply"))
		if err != nil || !ok {
			t.Fatalf("ReadDecide = %+v, %v, %v, want a press", d, ok, err)
		}
		return acted{d.Person, d.Refused}
	},
}

// actPress is a block_actions envelope of user, whose own workspace the payload gives as userTeam, pressing a button of
// a message in #shop of the fake's workspace, as the fake and Slack build one.
func actPress(user, userTeam, actionID, value string) slack.Envelope {
	payload, _ := json.Marshal(map[string]any{
		"type": "block_actions", "trigger_id": "1.2.fake", "team": map[string]any{"id": slacktest.Team}, "api_app_id": slacktest.AppID,
		"user": map[string]any{"id": user, "team_id": userTeam}, "channel": map[string]any{"id": shop},
		"container": map[string]any{"type": "message", "message_ts": rootTS, "channel_id": shop},
		"message":   map[string]any{"ts": rootTS},
		"actions":   []any{map[string]any{"action_id": actionID, "value": value, "type": "button"}},
	})
	return slack.Envelope{ID: "e", Type: "interactive", Payload: payload}
}

const fromElsewhere = "a Slack Connect channel or a person from another workspace"

// refusal is one kind of person the one check refuses, made so in the fake by set, with the words it refuses them in.
// A mention carries no workspace of the person, so a refusal by workspace is held only to a press.
type refusal struct {
	name, user, userTeam string
	set                  func(f *slacktest.Fake)
	why                  string
	pressOnly            bool
}

var refusals = []refusal{
	{
		name: "a member in a channel that became Slack Connect", user: kai, userTeam: slacktest.Team, why: fromElsewhere,
		set: func(f *slacktest.Fake) { f.AddChannel(slacktest.Channel{ID: shop, Name: "shop", ExtShared: true}) },
	},
	{
		name: "a guest", user: "U0G", userTeam: slacktest.Team, why: "a guest account",
		set: func(f *slacktest.Fake) { f.AddUser(slacktest.User{ID: "U0G", Guest: true, Email: "g@example.com"}) },
	},
	{
		name: "a person of another workspace of the organisation", user: "U0SIS", userTeam: "T0SISTER", why: fromElsewhere, pressOnly: true,
		set: func(f *slacktest.Fake) {
			f.AddUser(slacktest.User{ID: "U0SIS", Team: "T0SISTER", Email: "sis@example.com"})
		},
	},
}

// Every way a person acts goes through the one check of who may act in which channel, so each refuses the same people
// in the same words.
func TestEveryEntryPointRefusesTheSamePeopleInTheSameWords(t *testing.T) {
	t.Parallel()
	for _, c := range refusals {
		for name, read := range entries {
			if !c.heldTo(name) {
				continue
			}
			f := newFake(t)
			c.set(f)
			if got := read(t, readerOn(f, settings()), c.user, c.userTeam); !c.refuses(name, got) {
				t.Errorf("%s, %s: read %+v, want no person and %q", c.name, name, got, c.why)
			}
		}
	}
}

// heldTo tells whether the refusal holds for entry: a refusal by workspace holds only for a press.
func (c refusal) heldTo(entry string) bool {
	return !c.pressOnly || entry == "a pick" || entry == "a decide press"
}

// refuses tells whether what entry read is this refusal: no person, and its words where the entry says why.
func (c refusal) refuses(entry string, got acted) bool {
	return got.by == "" && (entry == "a pick" || got.why == c.why)
}

// A member in an ordinary channel acts through every entry point, so the one check refuses nobody it should take.
func TestEveryEntryPointTakesAMemberInItsOwnChannel(t *testing.T) {
	t.Parallel()
	for name, read := range entries {
		f := newFake(t)
		if got := read(t, readerOn(f, settings()), kai, slacktest.Team); got != (acted{by: "kai@example.com"}) {
			t.Errorf("%s: read %+v, want Kai taken", name, got)
		}
	}
}
