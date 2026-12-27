package slacktest

import "testing"

// The keys of the bot-token example of auth.test (https://docs.slack.dev/reference/methods/auth.test).
var authKeys = []string{"url", "team", "user", "team_id", "user_id", "bot_id"}

func TestAuthTestTellsTheWorkspaceAddressAndTeamInTheDocumentedShape(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	doc := ok(t, f, "auth.test", map[string]any{})
	hasKeys(t, "auth.test", doc, authKeys)
	if doc["url"] != "https://"+Domain+".slack.com/" || doc["team_id"] != Team || doc["user_id"] != BotUserID {
		t.Errorf("auth.test answered %v, want the workspace's address with its closing slash, its team and the bot", doc)
	}
}

func TestAuthTestGivesTheAddressATestSets(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.SetWorkspaceURL("https://acme.enterprise.slack.com/")
	if got := ok(t, f, "auth.test", map[string]any{})["url"]; got != "https://acme.enterprise.slack.com/" {
		t.Errorf("auth.test url %v, want the address set", got)
	}
}
