package github_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// replyRig has kai's conversation comment and kai's comment on a line of pull request 90, each as its mention's Origin.
type replyRig struct {
	*rig
	said, onLine domain.Origin
}

func newReplyRig(t *testing.T) replyRig {
	t.Helper()
	r := newRig(t)
	r.fake.AddInstallation("example-org", false, shop)
	r.fake.AddPullRequest(githubtest.PullRequest{Repo: shop, Number: 90, Title: "Add search", Author: "ana", SHA: "5f0e2b19c4d7", Branch: "search"})
	said := r.fake.AddComment(githubtest.Comment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app add a test"})
	line := r.fake.AddReviewComment(githubtest.ReviewComment{Repo: shop, Number: 90, Author: "kai", Body: "@moor-app rename this", Path: "src/search.go", Line: 12})
	origin := func(id int64, fragment string) domain.Origin {
		return domain.Origin{Surface: "GitHub", Account: "kai", Ref: fmt.Sprint(id), URL: fmt.Sprintf("https://github.com/%s/pull/90#%s%d", shop, fragment, id)}
	}
	return replyRig{rig: r, said: origin(said, "issuecomment-"), onLine: origin(line, "discussion_r")}
}

func (r replyRig) reply(to domain.Origin, text string) (string, error) {
	at, err := r.adapter.Reply(context.Background(), domain.Reply{To: to, Key: "reply-github-comment-" + to.Ref, Text: text, More: "https://moor.example/tasks/t1"})
	if err != nil {
		return "", fmt.Errorf("reply: %w", err)
	}
	return at, nil
}

func (r replyRig) appComments() []githubtest.Comment {
	var mine []githubtest.Comment
	for _, c := range r.fake.Comments() {
		if c.Author == githubtest.AppLogin {
			mine = append(mine, c)
		}
	}
	return mine
}

func (r replyRig) appReplies() []githubtest.ReviewComment {
	var mine []githubtest.ReviewComment
	for _, c := range r.fake.ReviewComments() {
		if c.Author == githubtest.AppLogin {
			mine = append(mine, c)
		}
	}
	return mine
}

func TestReplyPostsUnderTheMentionOnce(t *testing.T) {
	r := newReplyRig(t)
	at, err := r.reply(r.said, "Added. The change is pushed.")
	if err != nil {
		t.Fatal(err)
	}
	mine := r.appComments()
	if len(mine) != 1 {
		t.Fatalf("%d comments by the App, want 1", len(mine))
	}
	marker := "<!-- moor:reply-github-comment-" + r.said.Ref + " -->"
	want := marker + "\nIn reply to [kai's comment](" + r.said.URL + "):\n\nAdded. The change is pushed."
	if mine[0].Body != want || !strings.HasSuffix(at, fmt.Sprintf("#issuecomment-%d", mine[0].ID)) {
		t.Errorf("comment %q at %q, want %q", mine[0].Body, at, want)
	}
	if again, err := r.reply(r.said, "Added. The change is pushed."); err != nil || again != at || len(r.appComments()) != 1 {
		t.Errorf("again: %q %v, %d comments, want the first found", again, err, len(r.appComments()))
	}
}

func TestAReplyToACommentOnALineGoesInItsThreadOnce(t *testing.T) {
	r := newReplyRig(t)
	at, err := r.reply(r.onLine, "Renamed to findAll.")
	if err != nil {
		t.Fatal(err)
	}
	replies := r.appReplies()
	if len(replies) != 1 || replies[0].InReplyTo != mustID(t, r.onLine.Ref) || replies[0].Body != "<!-- moor:reply-github-comment-"+r.onLine.Ref+" -->\nRenamed to findAll." {
		t.Fatalf("replies %+v, want one in the thread of the comment on the line", replies)
	}
	if again, err := r.reply(r.onLine, "Renamed to findAll."); err != nil || again != at || len(r.appReplies()) != 1 {
		t.Errorf("again on the line: %q %v, %d replies", again, err, len(r.appReplies()))
	}
	if len(r.appComments()) != 0 {
		t.Errorf("a reply on a line also commented in the conversation")
	}
}

func mustID(t *testing.T, ref string) int64 {
	t.Helper()
	var n int64
	if _, err := fmt.Sscan(ref, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAReplyGitHubMadeDespiteA502IsFoundOnTheRetry(t *testing.T) {
	r := newReplyRig(t)
	r.fake.Break(githubtest.Outage{N: 1, Status: http.StatusBadGateway, Made: true})
	if _, err := r.reply(r.said, "Added."); err == nil || domain.SourceReason(err) != "GitHub answered 502" {
		t.Fatalf("err %v, want GitHub's 502", err)
	}
	if _, err := r.reply(r.said, "Added."); err != nil || len(r.appComments()) != 1 {
		t.Errorf("retry: %v, %d comments, want the one GitHub made", err, len(r.appComments()))
	}
}

func TestAFailedReplySaysWhyInWordsAPersonReads(t *testing.T) {
	r := newReplyRig(t)
	r.fake.Break(githubtest.Outage{N: 1, Status: http.StatusForbidden})
	if _, err := r.reply(r.said, "Added."); err == nil || !strings.HasPrefix(domain.SourceReason(err), "GitHub answered 403, ") {
		t.Errorf("403: %v", err)
	}
	r.fake.RemoveComment(mustID(t, r.onLine.Ref))
	if _, err := r.reply(r.onLine, "Renamed."); err == nil || domain.SourceReason(err) != "GitHub has no such comment or pull request now: it may have been deleted" {
		t.Errorf("deleted comment: %v", err)
	}
	if len(r.appComments())+len(r.appReplies()) != 0 {
		t.Errorf("a failed reply left %d comments and %d replies", len(r.appComments()), len(r.appReplies()))
	}
}

func TestALongReplyIsCutAndLinksTheRestInMoor(t *testing.T) {
	r := newReplyRig(t)
	if _, err := r.reply(r.said, strings.Repeat("word ", 20000)); err != nil {
		t.Fatal(err)
	}
	body := r.appComments()[0].Body
	if len(body) > 65000 || !strings.HasSuffix(body, "… [Read the rest in moor](https://moor.example/tasks/t1)") {
		t.Errorf("%d bytes, ending %q", len(body), body[max(0, len(body)-80):])
	}
}

func TestTheEyesGoOnAMentionOnlyWhereTheInstallationMayReact(t *testing.T) {
	cases := []struct {
		name   string
		grant  map[string]string
		onLine bool
		want   int
	}{
		{"conversation, Issues write", map[string]string{"issues": "write", "pull_requests": "write"}, false, 1},
		{"conversation, Issues read", map[string]string{"issues": "read", "pull_requests": "write"}, false, 0},
		{"conversation, no Issues", map[string]string{"pull_requests": "write"}, false, 0},
		{"line, Pull requests write", map[string]string{"issues": "read", "pull_requests": "write"}, true, 1},
		{"line, Pull requests read", map[string]string{"issues": "write", "pull_requests": "read"}, true, 0},
	}
	for _, c := range cases {
		r := newReplyRig(t)
		r.fake.Grant(c.grant)
		to, path := r.said, "/repos/"+shop+"/issues/comments/"
		if c.onLine {
			to, path = r.onLine, "/repos/"+shop+"/pulls/comments/"
		}
		if err := r.adapter.Acknowledge(context.Background(), to); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		calls := r.fake.Count(http.MethodPost, path+to.Ref+"/reactions")
		got := r.fake.Reactions()
		if calls != c.want || len(got) != c.want || (c.want == 1 && (got[0].Content != "eyes" || got[0].User != githubtest.AppLogin || got[0].OnReview != c.onLine)) {
			t.Errorf("%s: %d reaction calls, reactions %+v, want %d", c.name, calls, got, c.want)
		}
	}
}

// A Reply built by hand with words the agent did not pass, as for a Slack thread, prints on GitHub only what it passed:
// the links here, on the conversation and on a line.
func TestGitHubPrintsOnlyWhatTheAgentPassedToTheReplyTool(t *testing.T) {
	r := newReplyRig(t)
	unasked := domain.UnaskedAt(domain.Origin{Surface: domain.SurfaceSlack}, "proxy refused host internal.corp")
	for _, to := range []domain.Origin{r.said, r.onLine} {
		rep := domain.Reply{To: to, Key: "reply-hand-" + to.Ref, Links: "[Report v2](https://results.example/7/report)", Unasked: unasked}
		if _, err := r.adapter.Reply(context.Background(), rep); err != nil {
			t.Fatal(err)
		}
	}
	bodies := []string{}
	for _, c := range r.appComments() {
		bodies = append(bodies, c.Body)
	}
	for _, c := range r.appReplies() {
		bodies = append(bodies, c.Body)
	}
	for _, b := range bodies {
		t.Logf("GitHub got: %q", b)
		if strings.Contains(b, "internal.corp") || !strings.HasSuffix(b, "[Report v2](https://results.example/7/report)") {
			t.Errorf("comment %q, want only the links", b)
		}
	}
	if len(bodies) != 2 {
		t.Errorf("%d comments, want 2", len(bodies))
	}
}
