package slacktest

// authTest is auth.test, which tells whose token it is and where the workspace lives. The answer has the keys of the
// bot-token example on https://docs.slack.dev/reference/methods/auth.test: url, team, user, team_id, user_id and bot_id.
func (f *Fake) authTest(args) (map[string]any, error) {
	return map[string]any{"url": f.site, "team": "Fake Workspace", "user": "moor", "team_id": Team, "user_id": BotUserID, "bot_id": BotID}, nil
}

// SetWorkspaceURL sets the address auth.test gives, with its closing slash as Slack's example shows it. An Enterprise
// Grid workspace has another host form than domain.slack.com, which a test gives here.
func (f *Fake) SetWorkspaceURL(url string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.site = url
}
