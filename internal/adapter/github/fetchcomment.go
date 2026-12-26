package github

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// Comment reads one comment in the conversation of a pull request or an issue by its id, as it reads now, and says
// whether it is still there: a comment GitHub no longer has is not found, and no error. The comment is read as a new one
// is, so it Mentions the App only if its text now does, and its author's permission is read only if it is Addressed.
// A comment on a line of a diff has an id of its own kind, which this does not read.
// https://docs.github.com/en/rest/issues/comments#get-an-issue-comment
func (a *Adapter) Comment(ctx context.Context, repo domain.Repo, id int64) (domain.Comment, bool, error) {
	owner, name, _ := strings.Cut(string(repo.Path), "/")
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return domain.Comment{}, false, err
	}
	got, resp, err := c.Issues.GetComment(ctx, owner, name, id)
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return domain.Comment{}, false, nil
	}
	if err != nil {
		return domain.Comment{}, false, fmt.Errorf("read comment %d of %s: %w", id, repo.Path, err)
	}
	s, err := saidOf(got)
	if err != nil {
		return domain.Comment{}, false, err
	}
	comment, err := a.commentBy(ctx, repo, s)
	return comment, err == nil, err
}

// conversationLink is where a comment in a pull request or an issue is: /pull/ or /issues/, the number, and #issuecomment-.
var conversationLink = regexp.MustCompile(`/(pull|issues)/(\d+)#issuecomment-\d+$`)

// saidOf reads what GET /repos/{owner}/{repo}/issues/comments/{id} answered. The answer does not say whether its issue
// is a pull request, so the link into the conversation does.
func saidOf(c *github.IssueComment) (said, error) {
	m := conversationLink.FindStringSubmatch(c.GetHTMLURL())
	if m == nil || c.GetID() == 0 {
		return said{}, fmt.Errorf("comment %d is not in a pull request or an issue: %q", c.GetID(), c.GetHTMLURL())
	}
	number, err := strconv.Atoi(m[2])
	if err != nil {
		return said{}, fmt.Errorf("comment %d: the number in %q: %w", c.GetID(), c.GetHTMLURL(), err)
	}
	return said{
		action: string(domain.CommentCreated), number: number, onIssue: m[1] == "issues", id: c.GetID(), author: c.GetUser(),
		text: c.GetBody(), url: c.GetHTMLURL(),
	}, nil
}
