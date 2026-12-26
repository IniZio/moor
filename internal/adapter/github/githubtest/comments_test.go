package githubtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const shop = "example-org/shop-web"

// call makes a request to the fake as the adapter would and reads the answer as an object. token is the
// Authorization value after "token ", or empty for the App's own.
func call(t *testing.T, f *Fake, method, path, token, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, f.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "token "+token)
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	return resp.StatusCode, doc
}

func idOf(doc map[string]any) int64 { v, _ := doc["id"].(float64); return int64(v) }

func TestAReactionIsKeptOncePerUser(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	comment := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app add a test"})
	path := fmt.Sprintf("/repos/%s/issues/comments/%d/reactions", shop, comment)
	steps := []struct {
		name, token, body string
		status            int
	}{
		{"first eyes", "", `{"content":"eyes"}`, http.StatusCreated},
		{"the same user again", "", `{"content":"eyes"}`, http.StatusOK},
		{"another user, the same reaction", UserToken("lee"), `{"content":"eyes"}`, http.StatusCreated},
		{"the first user, another reaction", "", `{"content":"rocket"}`, http.StatusCreated},
	}
	var first map[string]any
	for _, s := range steps {
		status, doc := call(t, f, http.MethodPost, path, s.token, s.body)
		if status != s.status {
			t.Fatalf("%s: status %d, want %d", s.name, status, s.status)
		}
		hasKeys(t, s.name, doc, reactionKeys)
		hasKeys(t, s.name+" user", sub(t, s.name, doc, "user"), simpleUserKeys)
		if first == nil {
			first = doc
		} else if s.name == "the same user again" && idOf(doc) != idOf(first) {
			t.Errorf("a repeated reaction got id %d, want the first's %d", idOf(doc), idOf(first))
		}
	}
	if got := len(f.Reactions()); got != 3 {
		t.Errorf("%d reactions kept, want 3: %+v", got, f.Reactions())
	}
}

func TestAReactionOnAReviewCommentHasItsOwnPath(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	review := f.AddReviewComment(ReviewComment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app rename this", Path: "src/search.go", Line: 12})
	conversation := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app hello"})
	cases := []struct {
		name   string
		path   string
		status int
	}{
		{"a review comment on the pulls path", fmt.Sprintf("/repos/%s/pulls/comments/%d/reactions", shop, review), http.StatusCreated},
		{"a review comment on the issues path", fmt.Sprintf("/repos/%s/issues/comments/%d/reactions", shop, review), http.StatusNotFound},
		{"a conversation comment on the pulls path", fmt.Sprintf("/repos/%s/pulls/comments/%d/reactions", shop, conversation), http.StatusNotFound},
		{"an unknown comment", fmt.Sprintf("/repos/%s/pulls/comments/%d/reactions", shop, 7), http.StatusNotFound},
	}
	for _, c := range cases {
		status, doc := call(t, f, http.MethodPost, c.path, "", `{"content":"eyes"}`)
		if status != c.status {
			t.Errorf("%s: status %d, want %d", c.name, status, c.status)
		}
		if status == http.StatusCreated {
			hasKeys(t, c.name, doc, reactionKeys)
		}
	}
	if got := len(f.Reactions()); got != 1 {
		t.Errorf("%d reactions kept, want only the one on the review comment", got)
	}
}

func TestAReactionOutsideGitHubsListIsRefused(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	comment := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "hi"})
	path := fmt.Sprintf("/repos/%s/issues/comments/%d/reactions", shop, comment)
	for _, content := range []string{"+1", "-1", "laugh", "confused", "heart", "hooray", "rocket", "eyes"} {
		if status, _ := call(t, f, http.MethodPost, path, UserToken("u-"+content), `{"content":"`+content+`"}`); status != http.StatusCreated {
			t.Errorf("%s: status %d, want 201", content, status)
		}
	}
	for _, body := range []string{`{"content":"thumbsup"}`, `{"content":""}`, `{}`} {
		if status, _ := call(t, f, http.MethodPost, path, "", body); status != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d, want 422", body, status)
		}
	}
}

func TestAReplyToAReviewCommentLandsUnderIt(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	parent := f.AddReviewComment(ReviewComment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app rename this", Path: "src/search.go", Line: 12})
	status, doc := call(t, f, http.MethodPost, fmt.Sprintf("/repos/%s/pulls/90/comments/%d/replies", shop, parent), "", `{"body":"Renamed."}`)
	if status != http.StatusCreated {
		t.Fatalf("status %d, want 201", status)
	}
	hasKeys(t, "the reply", doc, reviewCommentKeys)
	hasKeys(t, "the reply's user", sub(t, "the reply", doc, "user"), simpleUserKeys)
	if got := int64(doc["in_reply_to_id"].(float64)); got != parent {
		t.Errorf("in_reply_to_id = %d, want %d", got, parent)
	}
	if doc["path"] != "src/search.go" || doc["body"] != "Renamed." || doc["line"] != float64(12) {
		t.Errorf("the reply is %v, want the parent's path and line and its own body", doc)
	}
	if user := sub(t, "the reply", doc, "user"); user["login"] != AppLogin {
		t.Errorf("the reply's user = %v, want %s", user["login"], AppLogin)
	}
	if got := f.ReviewComments(); len(got) != 2 || got[1].InReplyTo != parent {
		t.Errorf("review comments = %+v, want the parent and its reply", got)
	}
}

func TestAReplyIsNotFoundUnlessItAnswersATopLevelCommentOfThatPullRequest(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	parent := f.AddReviewComment(ReviewComment{Repo: shop, Number: 90, Author: "kai", Body: "top", Path: "a.go", Line: 1})
	_, reply := call(t, f, http.MethodPost, fmt.Sprintf("/repos/%s/pulls/90/comments/%d/replies", shop, parent), "", `{"body":"first"}`)
	conversation := f.AddComment(Comment{Repo: shop, Number: 90, Author: "kai", Body: "conversation"})
	cases := []struct{ name, path string }{
		{"a reply to a reply", fmt.Sprintf("/repos/%s/pulls/90/comments/%d/replies", shop, idOf(reply))},
		{"another pull request's comment", fmt.Sprintf("/repos/%s/pulls/91/comments/%d/replies", shop, parent)},
		{"another repository's comment", fmt.Sprintf("/repos/example-org/other/pulls/90/comments/%d/replies", parent)},
		{"a conversation comment", fmt.Sprintf("/repos/%s/pulls/90/comments/%d/replies", shop, conversation)},
		{"an unknown comment", fmt.Sprintf("/repos/%s/pulls/90/comments/%d/replies", shop, 5)},
	}
	for _, c := range cases {
		if status, _ := call(t, f, http.MethodPost, c.path, "", `{"body":"no"}`); status != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", c.name, status)
		}
	}
	if got := len(f.ReviewComments()); got != 2 {
		t.Errorf("%d review comments, want the parent and the one reply", got)
	}
}

func TestAConversationReplyIsAnIssueCommentWithTheDocumentedShape(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	status, doc := call(t, f, http.MethodPost, "/repos/"+shop+"/issues/90/comments", "", `{"body":"Added."}`)
	if status != http.StatusCreated {
		t.Fatalf("status %d, want 201", status)
	}
	hasKeys(t, "the comment", doc, issueCommentKeys)
	hasKeys(t, "the comment's user", sub(t, "the comment", doc, "user"), simpleUserKeys)
	if doc["body"] != "Added." || doc["html_url"] != "https://github.com/"+shop+"/pull/90#issuecomment-"+fmt.Sprint(idOf(doc)) {
		t.Errorf("the comment is %v", doc)
	}
	status, edited := call(t, f, http.MethodPatch, fmt.Sprintf("/repos/%s/issues/comments/%d", shop, idOf(doc)), "", `{"body":"Added, and pushed."}`)
	if status != http.StatusOK || edited["body"] != "Added, and pushed." {
		t.Errorf("edit: status %d, %v", status, edited)
	}
	hasKeys(t, "the edited comment", edited, issueCommentKeys)
	if got := f.Comments(); len(got) != 1 || got[0].Body != "Added, and pushed." {
		t.Errorf("comments = %+v", got)
	}
}

func TestACollaboratorsPermissionHasTheDocumentedShape(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	// The documented permission is one of admin, write, read, none, with maintain mapped to write and triage to read; role_name keeps the role.
	roles := []struct {
		role, permission string
		push, admin      bool
	}{
		{"admin", "admin", true, true},
		{"maintain", "write", true, false},
		{"write", "write", true, false},
		{"triage", "read", false, false},
		{"read", "read", false, false},
		{"none", "none", false, false},
	}
	for _, r := range roles {
		f.SetPermission(shop, "u-"+r.role, r.role)
	}
	for _, r := range roles {
		status, doc := call(t, f, http.MethodGet, fmt.Sprintf("/repos/%s/collaborators/u-%s/permission", shop, r.role), "", "")
		if status != http.StatusOK {
			t.Fatalf("%s: status %d", r.role, status)
		}
		hasKeys(t, r.role, doc, collaboratorPermissionKeys)
		user := sub(t, r.role, doc, "user")
		hasKeys(t, r.role+" user", user, collaboratorKeys)
		perms := sub(t, r.role, user, "permissions")
		if doc["permission"] != r.permission || doc["role_name"] != r.role || user["login"] != "u-"+r.role || perms["push"] != r.push || perms["admin"] != r.admin {
			t.Errorf("%s: got %v, want permission %s, push %v, admin %v", r.role, doc, r.permission, r.push, r.admin)
		}
	}
	if _, doc := call(t, f, http.MethodGet, "/repos/"+shop+"/collaborators/stranger/permission", "", ""); doc["permission"] != "none" || doc["role_name"] != "none" {
		t.Errorf("a stranger: %v, want none", doc)
	}
}
