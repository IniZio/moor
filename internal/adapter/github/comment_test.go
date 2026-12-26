package github_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	shop   = "example-org/shop-web"
	botTag = "@moor-app"
)

// commentRig is the adapter's hook served over HTTP, so the fake can deliver to it, with the App named moor-app and kai
// able to write to the shop.
func commentRig(t *testing.T) (*rig, githubtest.Hook) {
	t.Helper()
	r := newRig(t)
	r.fake.SetApp("moor-app", "Moor App")
	r.fake.AddInstallation("example-org", false, shop)
	r.fake.AddPullRequest(githubtest.PullRequest{Repo: shop, Number: 90, Title: "Add search", Author: "ana", SHA: "5f0e2b19c4d7", Branch: "search"})
	r.fake.SetPermission(shop, "kai", "write")
	srv := httptest.NewServer(r.hook)
	t.Cleanup(srv.Close)
	return r, githubtest.Hook{URL: srv.URL + "/hooks/github", Secret: secret}
}

// heard is the outcome of a mention that could reach a task, which moor does not pass on yet.
const heard = "noted: a mention of the bot, not passed to a task yet"

func TestAMentionIsReadIntoWhoSaidWhatAndWhetherItReachesTheBot(t *testing.T) {
	line := githubtest.CommentEvent{Path: "src/search.go", Line: 12}
	cases := []commentCase{
		{name: "a writer mentions the bot", role: "write", event: githubtest.CommentEvent{Body: botTag + " add a test"}, mentions: true, write: true, action: "created", outcome: heard},
		{name: "the bot's name in another case", role: "write", event: githubtest.CommentEvent{Body: "@Moor-App add a test"}, mentions: true, write: true, action: "created", outcome: heard},
		{name: "a maintainer mentions the bot", role: "maintain", event: githubtest.CommentEvent{Body: botTag + " add a test"}, mentions: true, write: true, action: "created", outcome: heard},
		{name: "a reader mentions the bot", role: "read", event: githubtest.CommentEvent{Body: botTag + " add a test"}, mentions: true, action: "created", outcome: "ignored: kai cannot write to example-org/shop-web"},
		{name: "a writer mentions the bot on a line of code", role: "write", event: githubtest.CommentEvent{Body: botTag + " rename this", Path: line.Path, Line: line.Line}, mentions: true, write: true, onLine: true, action: "created", outcome: heard},
		{name: "an edit of a comment that mentioned the bot", role: "write", event: githubtest.CommentEvent{Action: "edited", Was: botTag + " add a test", Body: "add a test"}, mentioned: true, action: "edited", outcome: "ignored: a comment that was edited"},
		{name: "an edit that keeps the mention", role: "write", event: githubtest.CommentEvent{Action: "edited", Was: botTag + " add a test", Body: botTag + " add two tests"}, mentions: true, mentioned: true, action: "edited", outcome: "ignored: a comment that was edited"},
		{name: "a delete of a comment that mentioned the bot", role: "write", event: githubtest.CommentEvent{Action: "deleted", Body: botTag + " add a test"}, mentions: true, mentioned: true, action: "deleted", dropsText: true, outcome: "ignored: a comment that was deleted"},
	}
	for _, c := range cases {
		r, hook := commentRig(t)
		r.fake.SetPermission(shop, "kai", c.role)
		c.event.Repo, c.event.Number, c.event.Commenter = shop, 90, "kai"
		if c.action != "created" {
			c.event.CommentID = r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: "kai", Body: c.event.Body})
		}
		sent, err := r.fake.SendComment(hook, c.event)
		if err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 1 {
			t.Fatalf("%s: delivery %v, status %d, %d at the sink", c.name, err, sent.Status, len(r.sink.got))
		}
		c.check(t, r.sink.got[0], sent.CommentID)
	}
}

// commentCase is a delivery and what the adapter should read of it. dropsText is true for a comment whose words
// nothing needs any more.
type commentCase struct {
	name      string
	role      string
	event     githubtest.CommentEvent
	mentions  bool
	mentioned bool
	write     bool
	onLine    bool
	dropsText bool
	action    domain.CommentAction
	outcome   string
}

// check holds the delivery as the sink got it to what the case says.
func (c commentCase) check(t *testing.T, in domain.Inbound, id int64) {
	t.Helper()
	got := in.Comment
	if got == nil {
		t.Fatalf("%s: no comment was read: %+v", c.name, in)
	}
	text := c.event.Body
	if c.dropsText {
		text = ""
	}
	want := domain.PullComment{Repo: domain.Repo{Host: domain.DefaultRepoHost, Path: shop}, Pull: 90, ID: id, OnLine: c.onLine, Action: c.action, Author: "kai", Text: text, Mentions: c.mentions, Mentioned: c.mentioned, CanWrite: c.write, URL: got.URL}
	if *got != want {
		t.Errorf("%s: comment\n got %+v\nwant %+v", c.name, *got, want)
	}
	if !strings.HasPrefix(got.URL, "https://github.com/"+shop+"/pull/90#") {
		t.Errorf("%s: URL %q is not a link into pull request 90", c.name, got.URL)
	}
	wantEvent := "issue_comment"
	if c.onLine {
		wantEvent = "pull_request_review_comment"
	}
	if in.Event != wantEvent || in.Action != string(c.action) || in.Ignored != c.outcome || in.Occurrence != nil {
		t.Errorf("%s: event %q action %q outcome %q occurrence %v, want %q %q %q and none", c.name, in.Event, in.Action, in.Ignored, in.Occurrence, wantEvent, c.action, c.outcome)
	}
}

// TestAnyOtherCommentLeavesNoTrace holds that a comment not addressed to the bot reaches no sink, so no row and no text
// of it is kept, and that GitHub is still answered 202 so it does not send it again.
func TestAnyOtherCommentLeavesNoTrace(t *testing.T) {
	fence := strings.Repeat("`", 3)
	cases := []struct {
		name  string
		event githubtest.CommentEvent
		was   bool
	}{
		{name: "no mention", event: githubtest.CommentEvent{Body: "looks good"}},
		{name: "a mention in a quote line", event: githubtest.CommentEvent{Body: "> " + botTag + " add a test\n\nthanks"}},
		{name: "a mention in a fenced block", event: githubtest.CommentEvent{Body: fence + "\n" + botTag + " add a test\n" + fence}},
		{name: "a mention in inline code", event: githubtest.CommentEvent{Body: "write `" + botTag + "` in a comment"}},
		{name: "another name that starts with the bot's", event: githubtest.CommentEvent{Body: "@moor-app-team add a test"}},
		{name: "the bot's own comment", event: githubtest.CommentEvent{Commenter: githubtest.AppLogin, Body: "Done. Ask " + botTag + " again."}},
		{name: "an edit of a comment that never mentioned the bot", event: githubtest.CommentEvent{Action: "edited", Was: "hi", Body: botTag + " add a test"}, was: true},
		{name: "a delete of a comment that never mentioned the bot", event: githubtest.CommentEvent{Action: "deleted", Body: "hi"}, was: true},
		{name: "a bot's edit of a comment that mentioned the bot", event: githubtest.CommentEvent{Action: "edited", Commenter: githubtest.AppLogin, Was: botTag + " go", Body: "go"}, was: true},
		{name: "a comment on a line of code with no mention", event: githubtest.CommentEvent{Body: "rename this", Path: "src/search.go", Line: 12}},
	}
	for _, c := range cases {
		r, hook := commentRig(t)
		c.event.Repo, c.event.Number = shop, 90
		if c.event.Commenter == "" {
			c.event.Commenter = "kai"
		}
		if c.was {
			c.event.CommentID = r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: c.event.Commenter, Body: c.event.Body})
		}
		sent, err := r.fake.SendComment(hook, c.event)
		if err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 0 {
			t.Errorf("%s: delivery %v, status %d, %d at the sink; want 202 and none", c.name, err, sent.Status, len(r.sink.got))
		}
	}
}

func TestACommentOnAnIssueIsNotACommentOnAPullRequest(t *testing.T) {
	r, hook := commentRig(t)
	sent, err := r.fake.SendComment(hook, githubtest.CommentEvent{Repo: shop, Number: 31, Issue: true, Commenter: "kai", Body: botTag + " look"})
	if err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 0 {
		t.Errorf("delivery %v, status %d, %d at the sink; want 202 and none", err, sent.Status, len(r.sink.got))
	}
}

func TestOnlyAMentionByAPersonCostsAPermissionRead(t *testing.T) {
	r, hook := commentRig(t)
	reads := func() int { return r.fake.Count(http.MethodGet, "/repos/"+shop+"/collaborators/") }
	send := func(commenter, body string) {
		t.Helper()
		if sent, err := r.fake.SendComment(hook, githubtest.CommentEvent{Repo: shop, Number: 90, Commenter: commenter, Body: body}); err != nil || sent.Status != http.StatusAccepted {
			t.Fatalf("delivery %v, status %d", err, sent.Status)
		}
	}
	send("kai", "looks good")
	send(githubtest.AppLogin, botTag+" again")
	send("kai", "> "+botTag+" quoted")
	if n := reads(); n != 0 {
		t.Errorf("%d permission reads for comments that cannot reach a task, want 0", n)
	}
	send("kai", botTag+" add a test")
	send("kai", botTag+" and a second one")
	if n := reads(); n != 2 {
		t.Errorf("%d permission reads for two mentions, want 2", n)
	}
	if n := r.fake.Count(http.MethodGet, "/app"); n != 1 {
		t.Errorf("the App was read %d times for five deliveries, want once", n)
	}
}

func TestAPermissionThatCannotBeReadMakesGitHubSendTheDeliveryAgain(t *testing.T) {
	r, hook := commentRig(t)
	r.fake.Uninstall("example-org")
	sent, err := r.fake.SendComment(hook, githubtest.CommentEvent{Repo: shop, Number: 90, Commenter: "kai", Body: botTag + " add a test"})
	if err != nil || sent.Status != http.StatusInternalServerError || len(r.sink.got) != 0 {
		t.Errorf("delivery %v, status %d, %d at the sink; want 500 and none", err, sent.Status, len(r.sink.got))
	}
}
