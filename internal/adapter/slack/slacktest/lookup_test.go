package slacktest

import "testing"

func userOf(t *testing.T, f *Fake, id string) map[string]any {
	t.Helper()
	doc := ok(t, f, "users.info", map[string]any{"user": id})
	return sub(t, "users.info", doc, "user")
}

func TestAUsersEmailShowsOnlyWithTheEmailScope(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddUser(User{ID: "U0NOMAIL", Name: "nomail"})
	user := userOf(t, f, kai)
	hasKeys(t, "users.info user", user, userKeys)
	hasKeys(t, "users.info profile", sub(t, "users.info user", user, "profile"), profileKeys)
	if got := sub(t, "user", user, "profile")["email"]; got != "kai@example.com" {
		t.Errorf("email %v, want Kai's with users:read.email", got)
	}
	if _, has := sub(t, "user", userOf(t, f, "U0NOMAIL"), "profile")["email"]; has {
		t.Error("a user with no email has one in the profile")
	}
	f.SetScopes("users:read")
	if _, has := sub(t, "user", userOf(t, f, kai), "profile")["email"]; has {
		t.Error("the profile shows an email without users:read.email")
	}
}

func TestUsersInfoSaysWhoIsAGuestOrFromAnotherWorkspace(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddUser(User{ID: "U0ONE", SingleChannelGuest: true})
	f.AddUser(User{ID: "U0AWAY", Connect: true})
	cases := []struct {
		id                              string
		restricted, ultra, stranger, is bool
	}{
		{kai, false, false, false, false},
		{guest, true, false, false, false},
		{"U0ONE", true, true, false, false},
		{"U0AWAY", false, false, true, false},
		{BotUserID, false, false, false, true},
	}
	for _, c := range cases {
		u := userOf(t, f, c.id)
		stranger, _ := u["is_stranger"].(bool)
		if u["is_restricted"] != c.restricted || u["is_ultra_restricted"] != c.ultra || stranger != c.stranger || u["is_bot"] != c.is {
			t.Errorf("%s: %v, want restricted %v, ultra %v, stranger %v, bot %v", c.id, u, c.restricted, c.ultra, c.stranger, c.is)
		}
	}
}

func TestUsersInfoErrors(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	if got := errorOf(t, f, "users.info", map[string]any{"user": "U0NONE"}); got != "user_not_found" {
		t.Errorf("an unknown user: error %q, want user_not_found", got)
	}
	if got := errorOf(t, f, "users.info", map[string]any{}); got != "missing_argument" {
		t.Errorf("no user: error %q, want missing_argument", got)
	}
}

func TestAConversationSaysWhetherItIsSharedOrPrivate(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(Channel{ID: "C0CONN", Name: "partners", ExtShared: true})
	f.AddChannel(Channel{ID: "G0PRIV", Name: "secret", Private: true})
	info := func(id string) map[string]any {
		return sub(t, "conversations.info", ok(t, f, "conversations.info", map[string]any{"channel": id}), "channel")
	}
	plain := info(shop)
	hasKeys(t, "conversations.info channel", plain, channelKeys)
	if plain["is_ext_shared"] != false || plain["is_private"] != false || plain["name"] != "shop" {
		t.Errorf("a plain channel: %v, want not shared, not private, named shop", plain)
	}
	if got := info("C0CONN"); got["is_ext_shared"] != true || got["is_shared"] != true {
		t.Errorf("a Slack Connect channel: %v, want is_ext_shared and is_shared", got)
	}
	if got := info("G0PRIV"); got["is_private"] != true || got["is_group"] != true || got["is_channel"] != false {
		t.Errorf("a private channel: %v, want is_private and is_group", got)
	}
}

func TestAConversationNeedsTheScopeOfItsKind(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.AddChannel(Channel{ID: "G0PRIV", Name: "secret", Private: true})
	f.AddChannel(Channel{ID: "G0OUT", Name: "elsewhere", Private: true, Members: []string{kai}})
	f.SetScopes("channels:read")
	cases := []struct{ channel, want string }{
		{shop, ""},
		{"G0PRIV", "missing_scope"},
		{"C0NONE", "channel_not_found"},
		{"G0OUT", "channel_not_found"},
	}
	for _, c := range cases {
		if got := errorOf(t, f, "conversations.info", map[string]any{"channel": c.channel}); got != c.want {
			t.Errorf("%s: error %q, want %q", c.channel, got, c.want)
		}
	}
	if got := errorOf(t, f, "conversations.info", map[string]any{}); got != "missing_argument" {
		t.Errorf("no channel: error %q, want missing_argument", got)
	}
}
