package githubtest

import (
	"fmt"
	"net/http"
	"testing"
)

// The route is GET /repos/{owner}/{repo}/issues/comments/{comment_id}. GitHub's reference ("Get an issue comment",
// https://docs.github.com/en/rest/issues/comments#get-an-issue-comment) documents 200 and 404 only. The product reads
// the comment's id, html_url, body and user (login, id and type).

func commentPath(repo string, id int64) string {
	return fmt.Sprintf("/repos/%s/issues/comments/%d", repo, id)
}

func TestAnIssueCommentIsReadByItsIDInTheDocumentedShape(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	onPull := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app add a test"})
	onIssue := f.AddComment(Comment{Repo: shop, Number: 31, OnIssue: true, Author: "ci-bot[bot]", Body: "@moor-app go"})
	cases := []struct {
		name, login, body, link, kind string
		id                            int64
	}{
		{"a comment in a pull request", "kai", "@moor-app add a test", "pull/90", "User", onPull},
		{"a comment on a plain issue by a bot", "ci-bot[bot]", "@moor-app go", "issues/31", "Bot", onIssue},
	}
	for _, c := range cases {
		status, doc := call(t, f, http.MethodGet, commentPath(shop, c.id), "", "")
		if status != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", c.name, status)
		}
		hasKeys(t, c.name, doc, issueCommentKeys)
		user := sub(t, c.name, doc, "user")
		hasKeys(t, c.name+" user", user, simpleUserKeys)
		want := fmt.Sprintf("https://github.com/%s/%s#issuecomment-%d", shop, c.link, c.id)
		if idOf(doc) != c.id || doc["body"] != c.body || doc["html_url"] != want || user["login"] != c.login || user["type"] != c.kind || int64(user["id"].(float64)) != UserID(c.login) {
			t.Errorf("%s: %v, want id %d, body %q, html_url %q, user %s (%s, id %d)", c.name, doc, c.id, c.body, want, c.login, c.kind, UserID(c.login))
		}
	}
}

func TestAnIssueCommentIsNotFoundWhenItIsGoneOrWasNeverAnIssueCommentOfThatRepository(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	kept := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "stays"})
	gone := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app go"})
	review := f.AddReviewComment(ReviewComment{Repo: shop, Number: 90, Author: "kai", Body: "on a line", Path: "a.go", Line: 1})
	f.RemoveComment(gone)
	cases := []struct {
		name, path string
		status     int
	}{
		{"the comment that stays", commentPath(shop, kept), http.StatusOK},
		{"a deleted comment", commentPath(shop, gone), http.StatusNotFound},
		{"an id never given", commentPath(shop, 5), http.StatusNotFound},
		{"a comment on a line of a diff, whose ids are its own kind", commentPath(shop, review), http.StatusNotFound},
		{"another repository's comment", commentPath("example-org/other", kept), http.StatusNotFound},
		{"an id that is not a number", "/repos/" + shop + "/issues/comments/latest", http.StatusNotFound},
	}
	for _, c := range cases {
		status, doc := call(t, f, http.MethodGet, c.path, "", "")
		if status != c.status {
			t.Errorf("%s: status %d, want %d", c.name, status, c.status)
		}
		if status == http.StatusNotFound && doc["message"] != "Not Found" {
			t.Errorf("%s: %v, want GitHub's Not Found message", c.name, doc)
		}
	}
}

func TestAnIssueCommentReadsAsItIsNowAfterAnEdit(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	id := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app add a test"})
	if status, _ := call(t, f, http.MethodPatch, commentPath(shop, id), "", `{"body":"never mind"}`); status != http.StatusOK {
		t.Fatalf("edit: status %d", status)
	}
	if _, doc := call(t, f, http.MethodGet, commentPath(shop, id), "", ""); doc["body"] != "never mind" {
		t.Errorf("body %v, want the edit", doc["body"])
	}
}

func TestAnIssueCommentReadFailsWhileTheFakeIsToldToBreak(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	id := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "hi"})
	f.Break(Outage{N: 1, Status: http.StatusBadGateway})
	if status, _ := call(t, f, http.MethodGet, commentPath(shop, id), "", ""); status != http.StatusBadGateway {
		t.Errorf("during the outage: status %d, want 502", status)
	}
	if status, _ := call(t, f, http.MethodGet, commentPath(shop, id), "", ""); status != http.StatusOK {
		t.Errorf("after the outage: status %d, want 200", status)
	}
}
