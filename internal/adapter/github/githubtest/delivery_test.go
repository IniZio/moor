package githubtest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// received is the one delivery a test's receiver last took.
type received struct {
	mu     sync.Mutex
	header http.Header
	body   []byte
}

// receiver stands in for the portal's hook: it keeps what it was sent and answers 202.
func receiver(t *testing.T) (*received, string) {
	t.Helper()
	got := &received{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got.mu.Lock()
		got.header, got.body = r.Header.Clone(), body
		got.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	return got, srv.URL + "/hooks/github"
}

func (r *received) doc(t *testing.T) map[string]any {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var doc map[string]any
	if err := json.Unmarshal(r.body, &doc); err != nil {
		t.Fatalf("the delivery is not JSON: %v: %s", err, r.body)
	}
	return doc
}

func TestSignMatchesGitHubsDocumentedTestVector(t *testing.T) {
	t.Parallel()
	// https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries, "Testing the webhook payload validation".
	got := Sign("It's a Secret to Everybody", []byte("Hello, World!"))
	if want := "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"; got != want {
		t.Errorf("Sign = %s, want %s", got, want)
	}
}

func TestACommentDeliveryIsHeadedAndSignedAsGitHubDoes(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	got, url := receiver(t)
	sent, err := f.SendComment(Hook{URL: url, Secret: "s3cret"}, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go"})
	if err != nil || sent.Status != http.StatusAccepted {
		t.Fatalf("send: %v, status %d", err, sent.Status)
	}
	h := got.header
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(got.body)
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); h.Get("X-Hub-Signature-256") != want {
		t.Errorf("X-Hub-Signature-256 = %q, want the HMAC-SHA256 hex of the body, %q", h.Get("X-Hub-Signature-256"), want)
	}
	guid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	switch {
	case h.Get("X-GitHub-Event") != "issue_comment":
		t.Errorf("X-GitHub-Event = %q", h.Get("X-GitHub-Event"))
	case !guid.MatchString(h.Get("X-GitHub-Delivery")) || h.Get("X-GitHub-Delivery") != sent.DeliveryID:
		t.Errorf("X-GitHub-Delivery = %q, want a GUID, %q", h.Get("X-GitHub-Delivery"), sent.DeliveryID)
	case !strings.HasPrefix(h.Get("User-Agent"), "GitHub-Hookshot/"):
		t.Errorf("User-Agent = %q, want the prefix GitHub-Hookshot/", h.Get("User-Agent"))
	case h.Get("Content-Type") != "application/json":
		t.Errorf("Content-Type = %q", h.Get("Content-Type"))
	case h.Get("X-GitHub-Hook-ID") == "" || h.Get("X-GitHub-Hook-Installation-Target-Type") != "integration" || h.Get("X-GitHub-Hook-Installation-Target-ID") == "":
		t.Errorf("the hook headers are %v", h)
	}
}

func TestADeliveryWithNoSecretCarriesNoSignature(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	got, url := receiver(t)
	if _, err := f.SendComment(Hook{URL: url}, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	if v := got.header.Get("X-Hub-Signature-256"); v != "" {
		t.Errorf("X-Hub-Signature-256 = %q, but GitHub signs only when the webhook has a secret", v)
	}
}

func TestAnIssueCommentDeliveryHasTheDocumentedShape(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	f.AddPullRequest(PullRequest{Repo: shop, Number: 90, Title: "Add search", Author: "ana", SHA: "5f0e2b19c4d7", Branch: "search"})
	got, url := receiver(t)
	created, err := f.SendComment(Hook{URL: url, Secret: "s"}, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []CommentEvent{
		{Action: "created", Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go again"},
		{Action: "edited", Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go now", Was: "@moor-app go", CommentID: created.CommentID},
		{Action: "deleted", Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go now", CommentID: created.CommentID},
	} {
		if _, err := f.SendComment(Hook{URL: url, Secret: "s"}, step); err != nil {
			t.Fatal(err)
		}
		checkIssueDelivery(t, step, got.doc(t))
	}
}

// checkIssueDelivery holds an issue_comment delivery to the documented shape.
func checkIssueDelivery(t *testing.T, step CommentEvent, doc map[string]any) {
	t.Helper()
	name := "issue_comment " + step.Action
	issue := sub(t, name, doc, "issue")
	hasKeys(t, name, doc, issueCommentEventKeys)
	hasKeys(t, name+" issue", issue, issueKeys)
	hasKeys(t, name+" issue.pull_request", sub(t, name+" issue", issue, "pull_request"), issuePullRequestKeys)
	hasKeys(t, name+" comment", sub(t, name, doc, "comment"), issueCommentKeys)
	hasKeys(t, name+" sender", sub(t, name, doc, "sender"), simpleUserKeys)
	if doc["action"] != step.Action || sub(t, name, doc, "repository")["full_name"] != shop || issue["number"] != float64(90) || issue["title"] != "Add search" {
		t.Errorf("%s: %v", name, doc)
	}
	if _, ok := sub(t, name, doc, "installation")["id"]; !ok {
		t.Errorf("%s has no installation id: %v", name, doc["installation"])
	}
	checkChanges(t, name, step, doc)
}

// checkChanges holds an edit to carry changes.body.from, the text before, and any other action to carry no changes.
func checkChanges(t *testing.T, name string, step CommentEvent, doc map[string]any) {
	t.Helper()
	changes, changed := doc["changes"].(map[string]any)
	if changed != (step.Action == "edited") {
		t.Errorf("%s: changes present = %v", name, changed)
	}
	if changed && sub(t, name, changes, "body")["from"] != step.Was {
		t.Errorf("%s: changes.body.from = %v, want the body before, %q", name, changes["body"], step.Was)
	}
}

func TestAReviewCommentDeliveryHasTheDocumentedShape(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	f.AddPullRequest(PullRequest{Repo: shop, Number: 90, Title: "Add search", Author: "ana", SHA: "5f0e2b19c4d7", Branch: "search"})
	got, url := receiver(t)
	hook := Hook{URL: url, Secret: "s"}
	top, err := f.SendComment(hook, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app rename", Path: "src/search.go", Line: 12})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []CommentEvent{
		{Action: "created", Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app and this", Path: "src/search.go", Line: 12, InReplyTo: top.CommentID},
		{Action: "edited", Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app rename it", Was: "@moor-app rename", Path: "src/search.go", Line: 12, CommentID: top.CommentID},
	} {
		if _, err := f.SendComment(hook, step); err != nil {
			t.Fatal(err)
		}
		if event := got.header.Get("X-GitHub-Event"); event != "pull_request_review_comment" {
			t.Fatalf("X-GitHub-Event = %q", event)
		}
		checkReviewDelivery(t, step, top.CommentID, got.doc(t))
	}
}

// checkReviewDelivery holds a pull_request_review_comment delivery to the documented shape.
func checkReviewDelivery(t *testing.T, step CommentEvent, top int64, doc map[string]any) {
	t.Helper()
	name := "pull_request_review_comment " + step.Action
	comment := sub(t, name, doc, "comment")
	hasKeys(t, name, doc, reviewCommentEventKeys)
	hasKeys(t, name+" pull_request", sub(t, name, doc, "pull_request"), eventPullRequestKeys)
	hasKeys(t, name+" comment", comment, reviewCommentKeys)
	if comment["path"] != "src/search.go" || sub(t, name, doc, "pull_request")["number"] != float64(90) {
		t.Errorf("%s: %v", name, doc)
	}
	reply, isReply := comment["in_reply_to_id"].(float64)
	if isReply != (step.InReplyTo != 0) || (isReply && int64(reply) != top) {
		t.Errorf("%s: in_reply_to_id = %v", name, comment["in_reply_to_id"])
	}
	checkChanges(t, name, step, doc)
}

func TestACommentDeliveryChangesWhatTheFakeHolds(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	_, url := receiver(t)
	hook := Hook{URL: url, Secret: "s"}
	sent, err := f.SendComment(hook, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go"})
	if err != nil {
		t.Fatal(err)
	}
	react := fmt.Sprintf("/repos/%s/issues/comments/%d/reactions", shop, sent.CommentID)
	if status, _ := call(t, f, http.MethodPost, react, "", `{"content":"eyes"}`); status != http.StatusCreated {
		t.Errorf("a reaction to the new comment: status %d, want 201", status)
	}
	if _, err := f.SendComment(hook, CommentEvent{Action: "edited", Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app stop", CommentID: sent.CommentID}); err != nil {
		t.Fatal(err)
	}
	if got := f.Comments(); len(got) != 1 || got[0].Body != "@moor-app stop" || got[0].Author != "kai" {
		t.Errorf("after the edit comments = %+v", got)
	}
	if _, err := f.SendComment(hook, CommentEvent{Action: "deleted", Repo: shop, Number: 90, Commenter: "kai", CommentID: sent.CommentID}); err != nil {
		t.Fatal(err)
	}
	if got := f.Comments(); len(got) != 0 {
		t.Errorf("after the delete comments = %+v", got)
	}
	if status, _ := call(t, f, http.MethodPost, react, "", `{"content":"rocket"}`); status != http.StatusNotFound {
		t.Errorf("a reaction to the deleted comment: status %d, want 404", status)
	}
}

func TestARedeliveryKeepsItsDeliveryID(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	got, url := receiver(t)
	hook := Hook{URL: url, Secret: "s"}
	first, err := f.SendComment(hook, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go"})
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.SendComment(hook, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go", CommentID: first.CommentID, DeliveryID: first.DeliveryID})
	if err != nil {
		t.Fatal(err)
	}
	if again.DeliveryID != first.DeliveryID || got.header.Get("X-GitHub-Delivery") != first.DeliveryID || again.CommentID != first.CommentID {
		t.Errorf("redelivery: %+v after %+v, header %q", again, first, got.header.Get("X-GitHub-Delivery"))
	}
	if n := len(f.Comments()); n != 1 {
		t.Errorf("%d comments after a redelivery, want 1", n)
	}
}

func TestABotCommenterIsTypedBot(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	got, url := receiver(t)
	if _, err := f.SendComment(Hook{URL: url, Secret: "s"}, CommentEvent{Repo: shop, Number: 90, Commenter: AppLogin, Body: "Added."}); err != nil {
		t.Fatal(err)
	}
	doc := got.doc(t)
	if sender := sub(t, "delivery", doc, "sender"); sender["type"] != "Bot" || sender["login"] != AppLogin {
		t.Errorf("sender = %v, want the App typed Bot", sender)
	}
	if user := sub(t, "delivery", sub(t, "delivery", doc, "comment"), "user"); user["type"] != "Bot" {
		t.Errorf("comment.user = %v, want typed Bot", user)
	}
}

func TestACommentOnAPlainIssueCarriesNoPullRequestKey(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	got, url := receiver(t)
	if _, err := f.SendComment(Hook{URL: url, Secret: "s"}, CommentEvent{Repo: shop, Number: 31, Issue: true, Commenter: "kai", Body: "@moor-app look"}); err != nil {
		t.Fatal(err)
	}
	doc := got.doc(t)
	issue := sub(t, "issue_comment", doc, "issue")
	hasKeys(t, "issue_comment issue", issue, issueKeys)
	if _, ok := issue["pull_request"]; ok {
		t.Errorf("an issue carries pull_request %v, which GitHub sets only on a pull request", issue["pull_request"])
	}
	if url, _ := sub(t, "issue_comment", doc, "comment")["html_url"].(string); !strings.Contains(url, "/issues/31#issuecomment-") {
		t.Errorf("comment html_url = %q, want a link into the issue", url)
	}
}

func TestSentCarriesWhatTheReceiverAnswered(t *testing.T) {
	t.Parallel()
	f := NewForTest(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"outcome":"noted"}`)
	}))
	t.Cleanup(srv.Close)
	sent, err := f.SendComment(Hook{URL: srv.URL, Secret: "s"}, CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: "@moor-app go"})
	if err != nil || sent.Status != http.StatusAccepted || sent.Reply != `{"outcome":"noted"}` {
		t.Errorf("sent %+v, err %v", sent, err)
	}
}
