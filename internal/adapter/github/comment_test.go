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

func TestACommentDeliveryIsReadIntoWhoSaidWhatAndWhetherItReachesTheBot(t *testing.T) {
	fence := strings.Repeat("`", 3)
	line := githubtest.CommentEvent{Path: "src/search.go", Line: 12}
	cases := []commentCase{
		{name: "a writer mentions the bot", role: "write", event: githubtest.CommentEvent{Body: botTag + " add a test"}, mentions: true, write: true, action: "created"},
		{name: "the bot's name in another case", role: "write", event: githubtest.CommentEvent{Body: "@Moor-App add a test"}, mentions: true, write: true, action: "created"},
		{name: "a mention in a quote line", role: "write", event: githubtest.CommentEvent{Body: "> " + botTag + " add a test\n\nthanks"}, action: "created", ignored: "ignored: a comment that does not mention the bot"},
		{name: "a mention in a fenced block", role: "write", event: githubtest.CommentEvent{Body: fence + "\n" + botTag + " add a test\n" + fence}, action: "created", ignored: "ignored: a comment that does not mention the bot"},
		{name: "a mention in inline code", role: "write", event: githubtest.CommentEvent{Body: "write `" + botTag + "` in a comment"}, action: "created", ignored: "ignored: a comment that does not mention the bot"},
		{name: "another name that starts with the bot's", role: "write", event: githubtest.CommentEvent{Body: "@moor-app-team add a test"}, action: "created", ignored: "ignored: a comment that does not mention the bot"},
		{name: "the bot's own comment", role: "write", event: githubtest.CommentEvent{Commenter: githubtest.AppLogin, Body: "Done. Ask " + botTag + " again."}, mentions: true, bot: true, action: "created", ignored: "ignored: a comment by a bot"},
		{name: "an edited comment", role: "write", event: githubtest.CommentEvent{Action: "edited", Was: "hi", Body: botTag + " add a test"}, mentions: true, action: "edited", ignored: "ignored: a comment that was edited"},
		{name: "a deleted comment", role: "write", event: githubtest.CommentEvent{Action: "deleted", Body: botTag + " add a test"}, mentions: true, action: "deleted", ignored: "ignored: a comment that was deleted"},
		{name: "a reader mentions the bot", role: "read", event: githubtest.CommentEvent{Body: botTag + " add a test"}, mentions: true, action: "created", ignored: "ignored: kai cannot write to example-org/shop-web"},
		{name: "a maintainer mentions the bot", role: "maintain", event: githubtest.CommentEvent{Body: botTag + " add a test"}, mentions: true, write: true, action: "created"},
		{name: "a writer mentions the bot on a line of code", role: "write", event: githubtest.CommentEvent{Body: botTag + " rename this", Path: line.Path, Line: line.Line}, mentions: true, write: true, onLine: true, action: "created"},
	}
	for _, c := range cases {
		r, hook := commentRig(t)
		r.fake.SetPermission(shop, "kai", c.role)
		c.event.Repo, c.event.Number = shop, 90
		if c.event.Commenter == "" {
			c.event.Commenter = "kai"
		}
		if c.action != "created" {
			c.event.CommentID = r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: c.event.Commenter, Body: c.event.Body})
		}
		sent, err := r.fake.SendComment(hook, c.event)
		if err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 1 {
			t.Fatalf("%s: delivery %v, status %d, %d at the sink", c.name, err, sent.Status, len(r.sink.got))
		}
		c.check(t, r.sink.got[0], sent.CommentID)
	}
}

// commentCase is a delivery and what the adapter should read of it.
type commentCase struct {
	name     string
	role     string
	event    githubtest.CommentEvent
	mentions bool
	write    bool
	bot      bool
	onLine   bool
	action   domain.CommentAction
	ignored  string
}

// check holds the delivery as the sink got it to what the case says.
func (c commentCase) check(t *testing.T, in domain.Inbound, id int64) {
	t.Helper()
	got := in.Comment
	if got == nil {
		t.Fatalf("%s: no comment was read: %+v", c.name, in)
	}
	want := domain.PullComment{Repo: domain.Repo{Host: domain.DefaultRepoHost, Path: shop}, Pull: 90, ID: id, OnLine: c.onLine, Action: c.action, Author: c.event.Commenter, Bot: c.bot, Text: c.event.Body, Mentions: c.mentions, CanWrite: c.write, URL: got.URL}
	if *got != want {
		t.Errorf("%s: comment\n got %+v\nwant %+v", c.name, *got, want)
	}
	if !strings.HasPrefix(got.URL, "https://github.com/"+shop+"/pull/90#") {
		t.Errorf("%s: URL %q is not a link into pull request 90", c.name, got.URL)
	}
	c.checkOutcome(t, in)
}

// checkOutcome holds why a delivery reaches no task, and that one that could starts none yet.
func (c commentCase) checkOutcome(t *testing.T, in domain.Inbound) {
	t.Helper()
	if c.ignored != "" && in.Ignored != c.ignored {
		t.Errorf("%s: outcome %q, want %q", c.name, in.Ignored, c.ignored)
	}
	if c.ignored == "" && (in.Ignored == "" || in.Occurrence != nil) {
		t.Errorf("%s: a heard comment started a task or gave no outcome: %+v", c.name, in)
	}
	wantEvent := "issue_comment"
	if c.onLine {
		wantEvent = "pull_request_review_comment"
	}
	if in.Event != wantEvent || (c.event.Action != "" && in.Action != c.event.Action) {
		t.Errorf("%s: event %q action %q", c.name, in.Event, in.Action)
	}
}

func TestACommentOnAnIssueIsNotACommentOnAPullRequest(t *testing.T) {
	r, hook := commentRig(t)
	sent, err := r.fake.SendComment(hook, githubtest.CommentEvent{Repo: shop, Number: 31, Issue: true, Commenter: "kai", Body: botTag + " look"})
	if err != nil || sent.Status != http.StatusAccepted || len(r.sink.got) != 1 {
		t.Fatalf("delivery %v, status %d, %d at the sink", err, sent.Status, len(r.sink.got))
	}
	if in := r.sink.got[0]; in.Comment != nil || in.Ignored != "ignored: a comment on an issue, not a pull request" {
		t.Errorf("comment %+v, outcome %q", in.Comment, in.Ignored)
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
