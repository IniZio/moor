package githubtest

import (
	"slices"
	"testing"
)

// The keys below are what GitHub's documentation marks required, copied from its published OpenAPI description
// (github/rest-api-description, descriptions/api.github.com/api.github.com.2022-11-28.json, schemas simple-user,
// issue-comment, pull-request-review-comment, reaction, repository-collaborator-permission and collaborator) and from
// its webhook reference (github/docs, src/webhooks/data/fpt/issue_comment.json and pull_request_review_comment.json,
// shown at https://docs.github.com/en/webhooks/webhook-events-and-payloads). They are the test's oracle, so the fake
// is held to the documented shape and not to what it happens to emit.
var (
	simpleUserKeys = []string{"avatar_url", "events_url", "followers_url", "following_url", "gists_url", "gravatar_id", "html_url", "id", "node_id", "login", "organizations_url", "received_events_url", "repos_url", "site_admin", "starred_url", "subscriptions_url", "type", "url"}

	issueCommentKeys = []string{"id", "node_id", "html_url", "issue_url", "user", "url", "created_at", "updated_at", "body", "author_association"}

	reviewCommentKeys = []string{"url", "id", "node_id", "pull_request_review_id", "diff_hunk", "path", "commit_id", "original_commit_id", "user", "body", "created_at", "updated_at", "html_url", "pull_request_url", "author_association", "_links", "line", "side"}

	reactionKeys = []string{"id", "node_id", "user", "content", "created_at"}

	collaboratorPermissionKeys = []string{"permission", "role_name", "user"}

	collaboratorKeys = append(slices.Clone(simpleUserKeys), "role_name", "permissions")

	// A delivery's top-level keys, and the issue and pull request objects they hold.
	issueCommentEventKeys  = []string{"action", "comment", "issue", "repository", "sender"}
	reviewCommentEventKeys = []string{"action", "comment", "pull_request", "repository", "sender"}
	issueKeys              = []string{"active_lock_reason", "assignee", "assignees", "author_association", "body", "closed_at", "comments", "comments_url", "created_at", "events_url", "html_url", "id", "labels", "labels_url", "locked", "milestone", "node_id", "number", "reactions", "repository_url", "state", "title", "updated_at", "url", "user"}
	issuePullRequestKeys   = []string{"url", "html_url", "diff_url", "patch_url", "merged_at"}
	eventPullRequestKeys   = []string{"_links", "active_lock_reason", "assignee", "assignees", "author_association", "base", "body", "closed_at", "comments_url", "commits_url", "created_at", "diff_url", "head", "html_url", "id", "issue_url", "labels", "locked", "merge_commit_sha", "merged_at", "milestone", "node_id", "number", "patch_url", "requested_reviewers", "requested_teams", "review_comment_url", "review_comments_url", "state", "statuses_url", "title", "updated_at", "url", "user"}
)

// hasKeys fails the test for each key the document under name lacks.
func hasKeys(t *testing.T, name string, doc map[string]any, keys []string) {
	t.Helper()
	for _, k := range keys {
		if _, ok := doc[k]; !ok {
			t.Errorf("%s has no %q, which GitHub's documentation requires; it has %v", name, k, keysOf(doc))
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

// sub reads doc[key] as an object, failing the test when it is not one.
func sub(t *testing.T, name string, doc map[string]any, key string) map[string]any {
	t.Helper()
	o, ok := doc[key].(map[string]any)
	if !ok {
		t.Fatalf("%s.%s = %v, want an object", name, key, doc[key])
	}
	return o
}
