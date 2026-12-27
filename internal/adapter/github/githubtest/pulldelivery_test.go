package githubtest

import (
	"net/http"
	"testing"
)

// The top-level keys GitHub's OpenAPI description requires of webhook-pull-request-opened.
var pullRequestEventKeys = []string{"action", "number", "pull_request", "repository", "sender"}

func TestAPullRequestDeliveryHasTheDocumentedShapeAndTypesABotAuthorBot(t *testing.T) {
	t.Parallel()
	for login, kind := range map[string]string{"dependabot[bot]": "Bot", "ana": "User"} {
		f := NewForTest(t)
		f.AddPullRequest(PullRequest{Repo: shop, Number: 7, Title: "Bump lodash", Author: login, SHA: "abc123", Branch: "bump"})
		got, url := receiver(t)
		sent, err := f.SendPullRequest(Hook{URL: url, Secret: "s"}, PullRequestEvent{Action: "synchronize", Repo: shop, Number: 7})
		if err != nil || sent.Status != http.StatusAccepted || got.header.Get("X-GitHub-Event") != "pull_request" {
			t.Fatalf("%s: send %v, status %d, event %q", login, err, sent.Status, got.header.Get("X-GitHub-Event"))
		}
		doc := got.doc(t)
		hasKeys(t, "pull_request", doc, pullRequestEventKeys)
		pr := sub(t, "pull_request", doc, "pull_request")
		hasKeys(t, "pull_request pull_request", pr, eventPullRequestKeys)
		user := sub(t, "pull_request.pull_request", pr, "user")
		hasKeys(t, "pull_request.user", user, simpleUserKeys)
		if user["login"] != login || user["type"] != kind || doc["action"] != "synchronize" || doc["number"] != float64(7) {
			t.Errorf("%s: user %v, action %v, number %v; want typed %s", login, user, doc["action"], doc["number"], kind)
		}
	}
}
