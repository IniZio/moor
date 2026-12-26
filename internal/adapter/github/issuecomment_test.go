package github_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const issue = 31

func TestAPlainIssueMentionIsRead(t *testing.T) {
	r, hook := commentRig(t)
	sent, err := r.fake.SendComment(hook, githubtest.CommentEvent{Repo: shop, Number: issue, Issue: true, Commenter: "kai", Body: botTag + " why does checkout fail?"})
	if err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 1 {
		t.Fatalf("delivery %v, status %d, %d at the sink", err, sent.Status, len(r.sink.got))
	}
	in := r.sink.got[0]
	got := in.Comment
	if got == nil {
		t.Fatalf("no comment was read: %+v", in)
	}
	want := domain.Comment{
		Repo: domain.Repo{Host: domain.DefaultRepoHost, Path: shop}, Number: issue, OnIssue: true, ID: sent.CommentID, AuthorID: got.AuthorID,
		Action: domain.CommentCreated, Author: "kai", Text: botTag + " why does checkout fail?", Ask: "why does checkout fail?", Mentions: true, CanWrite: true, URL: got.URL, Surface: "GitHub",
	}
	if *got != want {
		t.Errorf("comment\n got %+v\nwant %+v", *got, want)
	}
	if !strings.HasPrefix(got.URL, "https://github.com/"+shop+"/issues/31#") {
		t.Errorf("URL %q is not a link into issue 31", got.URL)
	}
	if got.AuthorID == 0 {
		t.Errorf("no author id was read")
	}
	if in.Event != "issue_comment" || in.Action != "created" || in.Ignored != "" || in.Occurrence != nil {
		t.Errorf("event %q action %q outcome %q occurrence %v, want issue_comment created, no outcome and none", in.Event, in.Action, in.Ignored, in.Occurrence)
	}
}

func TestAReadersMentionOnAnIssueIsIgnored(t *testing.T) {
	r, hook := commentRig(t)
	r.fake.SetPermission(shop, "kai", "read")
	sent, err := r.fake.SendComment(hook, githubtest.CommentEvent{Repo: shop, Number: issue, Issue: true, Commenter: "kai", Body: botTag + " why does checkout fail?"})
	if err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 1 {
		t.Fatalf("delivery %v, status %d, %d at the sink", err, sent.Status, len(r.sink.got))
	}
	in := r.sink.got[0]
	if in.Comment == nil || !in.Comment.OnIssue || in.Comment.CanWrite || in.Ignored != "ignored: kai cannot write to example-org/shop-web" {
		t.Errorf("comment %+v, outcome %q; want a reader's mention on an issue, ignored", in.Comment, in.Ignored)
	}
	if in.Comment != nil && in.Comment.Unheard() != in.Ignored {
		t.Errorf("the domain says %q, the delivery says %q", in.Comment.Unheard(), in.Ignored)
	}
}

func TestAnyOtherCommentOnAnIssueLeavesNoTrace(t *testing.T) {
	r, hook := commentRig(t)
	for _, c := range []githubtest.CommentEvent{
		{Commenter: "kai", Body: "this fails for me too"},
		{Commenter: githubtest.AppLogin, Body: "Done. Ask " + botTag + " again."},
		{Commenter: "kai", Body: "> " + botTag + " quoted"},
	} {
		c.Repo, c.Number, c.Issue = shop, issue, true
		if sent, err := r.fake.SendComment(hook, c); err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 0 {
			t.Errorf("%q: delivery %v, status %d, %d at the sink; want 202 and none", c.Body, err, sent.Status, len(r.sink.got))
		}
	}
	if n := r.fake.Count(http.MethodGet, "/repos/"+shop+"/collaborators/"); n != 0 {
		t.Errorf("%d permission reads for comments on an issue that cannot reach a task, want 0", n)
	}
}

// userCommentPayload is a comment delivery with the numbers GitHub gives its user, as the issue_comment and
// pull_request_review_comment payloads document them: comment.user.id, issue.pull_request only on a pull request, and
// repository.owner.login.
// https://docs.github.com/en/webhooks/webhook-events-and-payloads#issue_comment
func userCommentPayload(event string, number int, onPull bool, userID int64) []byte {
	user := map[string]any{"login": "kai", "id": userID, "type": "User"}
	base := "https://github.com/" + shop
	doc := map[string]any{
		"action": "created", "sender": user, "installation": map[string]any{"id": 4242},
		"repository": map[string]any{"full_name": shop, "name": "shop-web", "owner": map[string]any{"login": "example-org"}},
	}
	switch {
	case event == "pull_request_review_comment":
		doc["pull_request"] = map[string]any{"number": number}
		doc["comment"] = map[string]any{"id": 9003, "user": user, "body": botTag + " rename this", "html_url": base + "/pull/90#discussion_r9003"}
	case onPull:
		doc["issue"] = map[string]any{"number": number, "pull_request": map[string]any{"url": "https://api.github.com/repos/" + shop + "/pulls/90"}}
		doc["comment"] = map[string]any{"id": 9001, "user": user, "body": botTag + " go", "html_url": base + "/pull/90#issuecomment-9001"}
	default:
		doc["issue"] = map[string]any{"number": number}
		doc["comment"] = map[string]any{"id": 9002, "user": user, "body": botTag + " go", "html_url": base + "/issues/31#issuecomment-9002"}
	}
	b, _ := json.Marshal(doc)
	return b
}

func TestTheCommentCarriesTheAuthorsUserID(t *testing.T) {
	cases := []struct {
		name, event string
		number      int
		onPull      bool
		onIssue     bool
	}{
		{name: "a comment in a pull request", event: "issue_comment", number: 90, onPull: true},
		{name: "a comment on a plain issue", event: "issue_comment", number: issue, onIssue: true},
		{name: "a comment on a line of a diff", event: "pull_request_review_comment", number: 90, onPull: true},
	}
	for _, c := range cases {
		r, _ := commentRig(t)
		rec := deliver(r.hook, c.event, "d-"+c.event, userCommentPayload(c.event, c.number, c.onPull, 7421), secret)
		if rec.Code != http.StatusAccepted || len(r.sink.got) != 1 || r.sink.got[0].Comment == nil {
			t.Fatalf("%s: status %d, the sink got %+v", c.name, rec.Code, r.sink.got)
		}
		got := r.sink.got[0].Comment
		if got.AuthorID != 7421 || got.Author != "kai" || got.Number != c.number || got.OnIssue != c.onIssue {
			t.Errorf("%s: author %q id %d, number %d, on an issue %v; want kai 7421 %d %v", c.name, got.Author, got.AuthorID, got.Number, got.OnIssue, c.number, c.onIssue)
		}
	}
}
