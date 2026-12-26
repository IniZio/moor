package githubtest

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

// Hook is where a delivery goes, and the webhook secret it is signed with. With no Secret it is not signed, as GitHub
// sends none for a webhook that has no secret.
type Hook struct{ URL, Secret string }

// CommentEvent is a person commenting on a pull request. With no Path it is a comment in the conversation, an
// issue_comment delivery; with a Path it is one on a line of the diff, a pull_request_review_comment delivery, and
// InReplyTo makes it a reply to a comment there.
type CommentEvent struct {
	// Action is created, edited or deleted, and created when empty.
	Action    string
	Repo      string
	Number    int
	Commenter string
	// Body is the comment's text; for edited it is the new one, and Was the text before.
	Body, Was string
	// CommentID names the comment an edit or a delete is about, or a created one a redelivery repeats. A created comment
	// with none is made new.
	CommentID int64
	Path      string
	Line      int
	InReplyTo int64
	// Issue makes Number a plain issue and not a pull request: issue_comment fires for both, and only a pull request's
	// issue carries a pull_request key.
	Issue bool
	// DeliveryID is the delivery's id, so a redelivery repeats it. Empty makes a new one.
	DeliveryID string
}

// Sent is what SendComment did: the comment's id, the delivery's, and the status and the body the receiver answered.
type Sent struct {
	CommentID  int64
	DeliveryID string
	Status     int
	Reply      string
}

// Sign is the X-Hub-Signature-256 of a payload: sha256= and the hex HMAC-SHA256 of its bytes under the webhook secret.
// https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries
func Sign(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// SendComment has a person comment on a pull request: the fake keeps the comment, so a reaction or a reply to it finds
// it, and the delivery GitHub would send is posted to the hook, headed and signed as GitHub does. It answers once the
// receiver has.
func (f *Fake) SendComment(h Hook, ev CommentEvent) (Sent, error) {
	if ev.Action == "" {
		ev.Action = "created"
	}
	if ev.DeliveryID == "" {
		ev.DeliveryID = newGUID()
	}
	f.mu.Lock()
	event, doc, id := f.commentDelivery(ev)
	f.mu.Unlock()
	body, err := json.Marshal(doc)
	if err != nil {
		return Sent{}, fmt.Errorf("encode the %s delivery: %w", event, err)
	}
	status, reply, err := post(h, event, ev.DeliveryID, body)
	return Sent{CommentID: id, DeliveryID: ev.DeliveryID, Status: status, Reply: reply}, err
}

func post(h Hook, event, delivery string, body []byte) (int, string, error) {
	req, err := http.NewRequest(http.MethodPost, h.URL, bytes.NewReader(body))
	if err != nil {
		return 0, "", fmt.Errorf("build the delivery: %w", err)
	}
	for k, v := range map[string]string{
		"Content-Type": "application/json", "User-Agent": "GitHub-Hookshot/fakegithub", "X-GitHub-Event": event,
		"X-GitHub-Delivery": delivery, "X-GitHub-Hook-ID": "42", "X-GitHub-Hook-Installation-Target-Type": "integration",
		"X-GitHub-Hook-Installation-Target-ID": "17",
	} {
		req.Header.Set(k, v)
	}
	if h.Secret != "" {
		req.Header.Set("X-Hub-Signature-256", Sign(h.Secret, body))
	}
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Minute}).Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("send the delivery: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return resp.StatusCode, "", fmt.Errorf("read the receiver's answer: %w", err)
	}
	return resp.StatusCode, string(reply), nil
}

// newGUID makes a delivery id, which GitHub names a globally unique identifier.
func newGUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// commentDelivery applies the event to what the fake holds and gives the delivery's event name, its payload and the
// comment's id.
func (f *Fake) commentDelivery(ev CommentEvent) (string, map[string]any, int64) {
	doc := f.eventBase(ev)
	if ev.Path == "" {
		c := f.issueFor(ev)
		doc["comment"], doc["issue"] = issueCommentDoc(c), f.issueDoc(ev.Repo, ev.Number, ev.Issue)
		return "issue_comment", doc, c.ID
	}
	c := f.reviewFor(ev)
	doc["comment"], doc["pull_request"] = reviewCommentDoc(c, f.headSHA(ev.Repo, ev.Number)), f.pullDoc(ev.Repo, ev.Number)
	return "pull_request_review_comment", doc, c.ID
}

// issueFor makes, edits or removes the conversation comment the event is about, and gives it as the delivery shows it.
func (f *Fake) issueFor(ev CommentEvent) Comment {
	i := slices.IndexFunc(f.comments, func(c Comment) bool { return ev.CommentID != 0 && c.Repo == ev.Repo && c.ID == ev.CommentID })
	held := Comment{ID: ev.CommentID, Repo: ev.Repo, Number: ev.Number, Body: ev.Body, Author: ev.Commenter, At: time.Now(), OnIssue: ev.Issue}
	switch {
	case i < 0 && ev.Action == "created":
		return f.addComment(held)
	case i < 0:
		return held
	case ev.Action == "edited":
		f.comments[i].Body = ev.Body
	case ev.Action == "deleted":
		held = f.comments[i]
		f.comments = slices.Delete(f.comments, i, i+1)
		return held
	}
	return f.comments[i]
}

// reviewFor is issueFor for a comment on a line of the diff.
func (f *Fake) reviewFor(ev CommentEvent) ReviewComment {
	i := slices.IndexFunc(f.reviews, func(c ReviewComment) bool { return ev.CommentID != 0 && c.Repo == ev.Repo && c.ID == ev.CommentID })
	held := ReviewComment{ID: ev.CommentID, Repo: ev.Repo, Number: ev.Number, Body: ev.Body, Author: ev.Commenter, Path: ev.Path, Line: ev.Line, InReplyTo: ev.InReplyTo, At: time.Now()}
	switch {
	case i < 0 && ev.Action == "created":
		return f.addReviewComment(held)
	case i < 0:
		return held
	case ev.Action == "edited":
		f.reviews[i].Body = ev.Body
	case ev.Action == "deleted":
		held = f.reviews[i]
		f.reviews = slices.Delete(f.reviews, i, i+1)
		return held
	}
	return f.reviews[i]
}
