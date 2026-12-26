package githubtest

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

// The payloads follow https://docs.github.com/en/webhooks/webhook-events-and-payloads for issue_comment and
// pull_request_review_comment: their top-level fields, and the issue and pull request objects they carry.

// eventBase is what every comment delivery has: the action, the repository, the sender, the installation the App
// was reached through, and for an edit what changed.
func (f *Fake) eventBase(ev CommentEvent) map[string]any {
	doc := map[string]any{
		"action": ev.Action, "repository": f.repoDoc(ev.Repo), "sender": simpleUser(ev.Commenter),
		"installation": map[string]any{"id": 4242, "node_id": "MDIzOkludGVncmF0aW9uNDI0Mg=="},
	}
	if ev.Action == "edited" {
		doc["changes"] = map[string]any{"body": map[string]string{"from": ev.Was}}
	}
	return doc
}

func (f *Fake) repoDoc(repo string) map[string]any {
	owner, name, _ := strings.Cut(repo, "/")
	return map[string]any{
		"id": userID(repo), "node_id": fmt.Sprintf("R_%d", userID(repo)), "name": name, "full_name": repo,
		"private": f.private[strings.ToLower(repo)], "owner": simpleUser(owner), "html_url": origin + "/" + repo,
		"url": apiURL + "/repos/" + repo, "default_branch": cmp.Or(f.branches[strings.ToLower(repo)], "main"),
	}
}

// issueDoc is the issue a conversation comment belongs to: a pull request's own, or with plain a plain issue, which has no
// pull_request key.
func (f *Fake) issueDoc(repo string, n int, plain bool) map[string]any {
	pr := f.prs[key(repo, n)]
	base := fmt.Sprintf("%s/repos/%s/issues/%d", apiURL, repo, n)
	pull := fmt.Sprintf("%s/repos/%s/pulls/%d", apiURL, repo, n)
	html := fmt.Sprintf("%s/%s/pull/%d", origin, repo, n)
	if plain {
		html = fmt.Sprintf("%s/%s/issues/%d", origin, repo, n)
	}
	now := stamp(time.Now())
	doc := map[string]any{
		"active_lock_reason": nil, "assignee": nil, "assignees": []any{}, "author_association": "NONE", "body": pr.Body, "closed_at": nil,
		"comments": len(f.comments), "comments_url": base + "/comments", "created_at": now, "events_url": base + "/events", "html_url": html,
		"id": 5000 + n, "labels": []any{}, "labels_url": base + "/labels{/name}", "locked": false, "milestone": nil, "node_id": fmt.Sprintf("PR_%d", n),
		"number": n, "reactions": map[string]any{"url": base + "/reactions", "total_count": 0}, "repository_url": apiURL + "/repos/" + repo,
		"state": "open", "title": pr.Title, "updated_at": now, "url": base, "user": simpleUser(cmp.Or(pr.Author, "ana")),
	}
	if !plain {
		doc["pull_request"] = map[string]any{"url": pull, "html_url": html, "diff_url": html + ".diff", "patch_url": html + ".patch", "merged_at": nil}
	}
	return doc
}

// pullDoc is the pull request a comment on its diff belongs to.
func (f *Fake) pullDoc(repo string, n int) map[string]any {
	pr := f.prs[key(repo, n)]
	pull := fmt.Sprintf("%s/repos/%s/pulls/%d", apiURL, repo, n)
	issue := fmt.Sprintf("%s/repos/%s/issues/%d", apiURL, repo, n)
	html := fmt.Sprintf("%s/%s/pull/%d", origin, repo, n)
	now := stamp(time.Now())
	link := func(href string) map[string]string { return map[string]string{"href": href} }
	return map[string]any{
		"_links":             map[string]any{"self": link(pull), "html": link(html), "issue": link(issue), "comments": link(issue + "/comments"), "review_comments": link(pull + "/comments")},
		"active_lock_reason": nil, "assignee": nil, "assignees": []any{}, "author_association": "NONE", "body": pr.Body, "closed_at": nil,
		"comments_url": issue + "/comments", "commits_url": pull + "/commits", "created_at": now, "diff_url": html + ".diff",
		"head": f.sideDoc(cmp.Or(pr.Fork, repo), cmp.Or(pr.Branch, "head"), f.headSHA(repo, n)), "base": f.sideDoc(repo, "main", f.headSHA(repo, n)),
		"html_url": html, "id": 5000 + n, "issue_url": issue, "labels": []any{}, "locked": false, "merge_commit_sha": nil, "merged_at": nil,
		"milestone": nil, "node_id": fmt.Sprintf("PR_%d", n), "number": n, "patch_url": html + ".patch", "requested_reviewers": []any{}, "requested_teams": []any{},
		"review_comment_url": apiURL + "/repos/" + repo + "/pulls/comments{/number}", "review_comments_url": pull + "/comments", "state": "open",
		"statuses_url": fmt.Sprintf("%s/repos/%s/statuses/%s", apiURL, repo, f.headSHA(repo, n)), "title": pr.Title, "updated_at": now, "url": pull,
		"user": simpleUser(cmp.Or(pr.Author, "ana")),
	}
}

// sideDoc is the head or the base of a pull request.
func (f *Fake) sideDoc(repo, ref, sha string) map[string]any {
	owner, _, _ := strings.Cut(repo, "/")
	return map[string]any{"label": owner + ":" + ref, "ref": ref, "sha": sha, "user": simpleUser(owner), "repo": f.repoDoc(repo)}
}
