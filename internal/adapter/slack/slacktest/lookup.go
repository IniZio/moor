package slacktest

// userInfo is users.info. The profile has an email only for a bot with users:read.email and a user who has one.
func (f *Fake) userInfo(a args) (map[string]any, error) {
	if !a.has("user") {
		return nil, missing("user")
	}
	u, ok := f.users[a.str("user")]
	if !ok {
		return nil, fail("user_not_found")
	}
	profile := map[string]any{"real_name": u.RealName, "display_name": u.DisplayName, "real_name_normalized": u.RealName, "display_name_normalized": u.DisplayName, "team": Team, "avatar_hash": "g" + u.ID, "status_text": "", "status_emoji": "", "image_original": avatar(u, "original"), "image_24": avatar(u, "24"), "image_32": avatar(u, "32"), "image_48": avatar(u, "48"), "image_72": avatar(u, "72"), "image_192": avatar(u, "192"), "image_512": avatar(u, "512")}
	if u.Email != "" && f.hasScope(f.scopes, "users:read.email") {
		profile["email"] = u.Email
	}
	doc := map[string]any{
		"id": u.ID, "team_id": u.team(), "name": u.Name, "deleted": u.Deleted, "real_name": u.RealName, "profile": profile,
		"is_admin": false, "is_owner": false, "is_primary_owner": false, "is_restricted": u.Guest || u.SingleChannelGuest,
		"is_ultra_restricted": u.SingleChannelGuest, "is_bot": u.ID == BotUserID, "updated": f.now(), "is_app_user": false,
		"color": "9f69e7", "tz": "UTC", "tz_label": "Coordinated Universal Time", "tz_offset": 0, "has_2fa": false,
	}
	if !u.NoEmailConfirmed {
		doc["is_email_confirmed"] = !u.EmailUnconfirmed
	}
	if u.Connect {
		doc["is_stranger"] = true
	}
	return map[string]any{"user": doc}, nil
}

// conversationInfo is conversations.info. Its scope is held before it runs: channels:read for a public channel and
// groups:read for a private one.
func (f *Fake) conversationInfo(a args) (map[string]any, error) {
	c, err := f.channelOf(a, "channel")
	if err != nil {
		return nil, err
	}
	shared := []string{Team}
	if c.ExtShared {
		shared = append(shared, "T0OTHER")
	}
	empty := map[string]any{"value": "", "creator": "", "last_set": 0}
	return map[string]any{"channel": map[string]any{
		"id": c.ID, "name": c.Name, "name_normalized": c.Name, "created": 1_700_000_000, "updated": f.now() * 1000, "creator": BotUserID,
		"is_channel": !c.Private, "is_group": c.Private, "is_im": false, "is_mpim": false, "is_private": c.Private,
		"is_archived": c.Archived, "is_general": c.Name == "general", "is_frozen": false, "unlinked": 0,
		"is_shared": c.ExtShared, "is_ext_shared": c.ExtShared, "is_org_shared": false, "is_pending_ext_shared": false,
		"pending_shared": []string{}, "pending_connected_team_ids": []string{}, "shared_team_ids": shared, "context_team_id": Team,
		"parent_conversation": nil, "topic": empty, "purpose": empty, "previous_names": []string{},
	}}, nil
}

// team is the workspace the person belongs to: another one for a person of a Slack Connect channel.
func (u User) team() string {
	switch {
	case u.Connect:
		return "T0OTHER"
	case u.Team != "":
		return u.Team
	}
	return Team
}

func avatar(u User, size string) string {
	return "https://avatars.example/" + u.ID + "/" + size + ".png"
}
