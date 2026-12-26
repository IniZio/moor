package githubtest

import (
	"fmt"
	"hash/fnv"
	"strings"
	"time"
)

// The shapes below follow GitHub's documentation: the REST description at
// https://github.com/github/rest-api-description (schemas simple-user, issue-comment, pull-request-review-comment,
// reaction, repository-collaborator-permission, collaborator) and the pages of https://docs.github.com/en/rest.

const (
	origin = "https://github.com"
	apiURL = "https://api.github.com"
)

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// UserID is the id the fake gives a login, in a user field and in GET /user alike.
func UserID(login string) int64 { return userID(login) }

func userID(login string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(login)))
	return int64(10000 + h.Sum32()%90000)
}

// UserID is the number the fake gives the account login, as GitHub's user.id.
func UserID(login string) int64 { return userID(login) }

// simpleUser is a person or bot as the API shows them in a user field.
func simpleUser(login string) map[string]any {
	base := apiURL + "/users/" + login
	kind := "User"
	if strings.HasSuffix(login, "[bot]") {
		kind = "Bot"
	}
	return map[string]any{
		"login": login, "id": userID(login), "node_id": fmt.Sprintf("U_%d", userID(login)),
		"avatar_url": fmt.Sprintf("https://avatars.githubusercontent.com/u/%d?v=4", userID(login)), "gravatar_id": "",
		"url": base, "html_url": origin + "/" + login,
		"followers_url": base + "/followers", "following_url": base + "/following{/other_user}", "gists_url": base + "/gists{/gist_id}",
		"starred_url": base + "/starred{/owner}{/repo}", "subscriptions_url": base + "/subscriptions", "organizations_url": base + "/orgs",
		"repos_url": base + "/repos", "events_url": base + "/events{/privacy}", "received_events_url": base + "/received_events",
		"type": kind, "site_admin": false,
	}
}

// issueCommentDoc is a pull request's conversation comment, as GET /repos/{owner}/{repo}/issues/comments/{id} answers.
func issueCommentDoc(c Comment) map[string]any {
	kind := "pull"
	if c.OnIssue {
		kind = "issues"
	}
	return map[string]any{
		"id": c.ID, "node_id": fmt.Sprintf("IC_%d", c.ID), "url": fmt.Sprintf("%s/repos/%s/issues/comments/%d", apiURL, c.Repo, c.ID),
		"html_url": fmt.Sprintf("%s/%s/%s/%d#issuecomment-%d", origin, c.Repo, kind, c.Number, c.ID), "body": c.Body,
		"user": simpleUser(c.Author), "created_at": stamp(c.At), "updated_at": stamp(c.At),
		"issue_url": fmt.Sprintf("%s/repos/%s/issues/%d", apiURL, c.Repo, c.Number), "author_association": "NONE",
	}
}

// reviewCommentDoc is a comment on a line of a diff, as GET /repos/{owner}/{repo}/pulls/comments/{id} answers. sha is the
// pull request's head commit.
func reviewCommentDoc(c ReviewComment, sha string) map[string]any {
	self := fmt.Sprintf("%s/repos/%s/pulls/comments/%d", apiURL, c.Repo, c.ID)
	pull := fmt.Sprintf("%s/repos/%s/pulls/%d", apiURL, c.Repo, c.Number)
	html := fmt.Sprintf("%s/%s/pull/%d#discussion_r%d", origin, c.Repo, c.Number, c.ID)
	doc := map[string]any{
		"url": self, "id": c.ID, "node_id": fmt.Sprintf("PRRC_%d", c.ID), "pull_request_review_id": c.Review,
		"diff_hunk": "@@ -1,3 +1,3 @@", "path": c.Path, "position": c.Line, "original_position": c.Line,
		"commit_id": sha, "original_commit_id": sha, "user": simpleUser(c.Author), "body": c.Body,
		"created_at": stamp(c.At), "updated_at": stamp(c.At), "html_url": html, "pull_request_url": pull, "author_association": "NONE",
		"_links": map[string]any{"self": map[string]string{"href": self}, "html": map[string]string{"href": html}, "pull_request": map[string]string{"href": pull}},
		"line":   c.Line, "original_line": c.Line, "side": "RIGHT", "subject_type": "line",
	}
	if c.InReplyTo != 0 {
		doc["in_reply_to_id"] = c.InReplyTo
	}
	return doc
}

func reactionDoc(r Reaction, at time.Time) map[string]any {
	return map[string]any{"id": r.ID, "node_id": fmt.Sprintf("REA_%d", r.ID), "user": simpleUser(r.User), "content": r.Content, "created_at": stamp(at)}
}

// reactionContents are the reactions the API takes.
var reactionContents = map[string]bool{"+1": true, "-1": true, "laugh": true, "confused": true, "heart": true, "hooray": true, "rocket": true, "eyes": true}

// legacyPermission maps a role to the permission attribute: the legacy base roles admin, write, read and none, with
// maintain mapped to write and triage to read.
var legacyPermission = map[string]string{"admin": "admin", "maintain": "write", "write": "write", "triage": "read", "read": "read", "none": "none"}

// rank orders the roles, so a collaborator's permissions follow from their role.
var rank = map[string]int{"none": 0, "read": 1, "triage": 2, "write": 3, "maintain": 4, "admin": 5}

// collaboratorDoc is GET /repos/{owner}/{repo}/collaborators/{username}/permission.
func collaboratorDoc(user, role string) map[string]any {
	permission, ok := legacyPermission[role]
	if !ok {
		role, permission = "none", "none"
	}
	r := rank[role]
	u := simpleUser(user)
	u["role_name"] = role
	u["permissions"] = map[string]bool{"pull": r >= rank["read"], "triage": r >= rank["triage"], "push": r >= rank["write"], "maintain": r >= rank["maintain"], "admin": r >= rank["admin"]}
	return map[string]any{"permission": permission, "role_name": role, "user": u}
}
