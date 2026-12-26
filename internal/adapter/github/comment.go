package github

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// The comment events read: a comment in a pull request's conversation, which GitHub sends as issue_comment, and one on
// a line of its diff.
const (
	eventIssueComment  = "issue_comment"
	eventReviewComment = "pull_request_review_comment"
)

func isComment(event string) bool { return event == eventIssueComment || event == eventReviewComment }

// unrouted is the outcome of a comment that could reach a task but is not routed to one yet.
const unrouted = "ignored: a mention is not routed to a task yet"

// said is what a comment delivery says, whichever of the two events carried it.
type said struct {
	action string
	repo   *github.Repository
	pull   int
	isPull bool
	onLine bool
	id     int64
	author *github.User
	text   string
	url    string
}

// readComment reads a comment delivery into in.Comment. A comment on a plain issue is set aside. The permission of the
// author is read only for a comment that could reach a task, since any comment on any pull request is delivered. A
// failed read of the App or of a permission is an error, so that GitHub sends the delivery again.
func (a *Adapter) readComment(ctx context.Context, payload []byte, in *domain.Inbound) error {
	s, err := saidIn(in.Event, payload)
	if err != nil {
		return err
	}
	in.Action = s.action
	if !s.isPull {
		in.Ignored = "ignored: a comment on an issue, not a pull request"
		return nil
	}
	repo, err := domain.ParseRepo(s.repo.GetFullName())
	if err != nil {
		in.Ignored = "ignored: a comment on " + s.repo.GetFullName()
		return nil //nolint:nilerr // a repository whose name moor cannot read is not an error to send the delivery again for
	}
	slug, err := a.slugOf(ctx)
	if err != nil {
		return err
	}
	c := domain.PullComment{
		Repo: repo, Pull: s.pull, ID: s.id, OnLine: s.onLine, Action: domain.CommentAction(s.action), Author: s.author.GetLogin(),
		Bot: s.author.GetType() == "Bot" || strings.EqualFold(s.author.GetLogin(), slug+"[bot]"), Text: s.text, URL: s.url,
		Mentions: domain.MentionsApp(s.text, slug),
	}
	if c.Addressed() {
		if c.CanWrite, err = a.canWrite(ctx, s.repo, c.Author); err != nil {
			return err
		}
	}
	in.Comment, in.Ignored = &c, cmpOr(c.Unheard(), unrouted)
	return nil
}

// cmpOr is the first of a and b that is not empty.
func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// saidIn parses the payload of a comment event.
func saidIn(event string, payload []byte) (said, error) {
	parsed, err := github.ParseWebHook(event, payload)
	if err != nil {
		return said{}, fmt.Errorf("parse the payload: %w", err)
	}
	switch e := parsed.(type) {
	case *github.IssueCommentEvent:
		c := e.GetComment()
		return said{
			action: e.GetAction(), repo: e.GetRepo(), pull: e.GetIssue().GetNumber(), isPull: e.GetIssue().IsPullRequest(),
			id: c.GetID(), author: c.GetUser(), text: c.GetBody(), url: c.GetHTMLURL(),
		}, checkSaid(e.GetRepo(), c.GetID(), event)
	case *github.PullRequestReviewCommentEvent:
		c := e.GetComment()
		return said{
			action: e.GetAction(), repo: e.GetRepo(), pull: e.GetPullRequest().GetNumber(), isPull: true, onLine: true,
			id: c.GetID(), author: c.GetUser(), text: c.GetBody(), url: c.GetHTMLURL(),
		}, checkSaid(e.GetRepo(), c.GetID(), event)
	}
	return said{}, fmt.Errorf("a %s delivery that is not a comment event", event)
}

// checkSaid refuses a comment delivery that names no repository or no comment.
func checkSaid(repo *github.Repository, id int64, event string) error {
	if repo.GetFullName() == "" || id == 0 {
		return fmt.Errorf("a %s delivery with no repository or comment", event)
	}
	return nil
}
