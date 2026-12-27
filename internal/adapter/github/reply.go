package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// replyMax is how long a reply may be, below GitHub's 65536 characters for a comment.
const replyMax = 65000

// thread is where a mention was written: a comment on pull request pull, on a line of its diff or in its conversation.
type thread struct {
	owner, name string
	pull        int
	comment     int64
	onLine      bool
}

// threadOf reads the place of a mention from its Origin: the comment's address, which GitHub gives as
// /{owner}/{name}/pull/{n}#issuecomment-{id} in the conversation and #discussion_r{id} on a line, and its id as Ref.
func threadOf(o domain.Origin) (thread, error) {
	u, err := url.Parse(o.URL)
	if err != nil {
		return thread{}, fmt.Errorf("the comment's address %q: %w", o.URL, err)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	comment, cerr := strconv.ParseInt(o.Ref, 10, 64)
	if len(parts) != 4 || parts[2] != "pull" || cerr != nil {
		return thread{}, fmt.Errorf("%q with id %q is not a comment on a pull request", o.URL, o.Ref)
	}
	pull, err := strconv.Atoi(parts[3])
	if err != nil {
		return thread{}, fmt.Errorf("%q is not a comment on a pull request: %w", o.URL, err)
	}
	return thread{owner: parts[0], name: parts[1], pull: pull, comment: comment, onLine: strings.HasPrefix(u.Fragment, "discussion_r")}, nil
}

// replyMarker opens a reply, so the reply of the same key is found again.
func replyMarker(key string) string { return "<!-- moor:" + key + " -->" }

// replyBody is the comment of r: the marker, then a link to the mention for a comment in the conversation, which a reply
// in a thread needs not, then the text the agent asked for, cut to fit with a link to the rest. Nothing unasked is posted.
func replyBody(r domain.Reply, th thread) string {
	head := replyMarker(r.Key) + "\n"
	if !th.onLine {
		head += "In reply to [" + r.To.Account + "'s comment](" + r.To.URL + "):\n\n"
	}
	body := head + r.Asked()
	if len(body) <= replyMax {
		return body
	}
	more := "\n\n… [Read the rest in moor](" + r.More + ")"
	cut := []rune(body[:replyMax-len(more)])
	return strings.TrimRight(string(cut[:len(cut)-1]), " \n") + more
}

// Reply posts r under the comment r.To names: a reply in its thread for a comment on a line, else a comment in the
// conversation that links it. It looks for a reply of the same key first, so a retry or another replica finds the one
// posted and posts nothing more. It gives the reply's address.
func (a *Adapter) Reply(ctx context.Context, r domain.Reply) (string, error) {
	th, err := threadOf(r.To)
	if err != nil {
		return "", err
	}
	c, err := a.forRepo(ctx, th.owner, th.name)
	if err != nil {
		return "", sourceError(ctx, err)
	}
	if th.onLine {
		at, err := replyOnLine(ctx, c, th, r.Key, replyBody(r, th))
		return at, replyError(ctx, err)
	}
	at, err := replyInConversation(ctx, c, th, r.Key, replyBody(r, th))
	return at, replyError(ctx, err)
}

func replyInConversation(ctx context.Context, c *github.Client, th thread, key, body string) (string, error) {
	found, ok, err := firstOnPages(func(page int) ([]*github.IssueComment, *github.Response, error) {
		return c.Issues.ListComments(ctx, th.owner, th.name, th.pull, &github.IssueListCommentsOptions{ListOptions: github.ListOptions{Page: page, PerPage: 100}})
	}, func(have *github.IssueComment) bool { return strings.HasPrefix(have.GetBody(), replyMarker(key)) })
	if err != nil || ok {
		return found.GetHTMLURL(), wrapIf("list the comments of pull request "+strconv.Itoa(th.pull), err)
	}
	made, _, err := c.Issues.CreateComment(ctx, th.owner, th.name, th.pull, &github.IssueComment{Body: &body})
	if err != nil {
		return "", fmt.Errorf("comment on pull request %d: %w", th.pull, err)
	}
	return made.GetHTMLURL(), nil
}

func replyOnLine(ctx context.Context, c *github.Client, th thread, key, body string) (string, error) {
	found, ok, err := firstOnPages(func(page int) ([]*github.PullRequestComment, *github.Response, error) {
		return c.PullRequests.ListComments(ctx, th.owner, th.name, th.pull, &github.PullRequestListCommentsOptions{ListOptions: github.ListOptions{Page: page, PerPage: 100}})
	}, func(have *github.PullRequestComment) bool {
		return have.GetInReplyTo() == th.comment && strings.HasPrefix(have.GetBody(), replyMarker(key))
	})
	if err != nil || ok {
		return found.GetHTMLURL(), wrapIf("list the comments on the lines of pull request "+strconv.Itoa(th.pull), err)
	}
	path := fmt.Sprintf("repos/%s/%s/pulls/%d/comments/%d/replies", th.owner, th.name, th.pull, th.comment)
	req, err := c.NewRequest(ctx, http.MethodPost, path, map[string]string{"body": body})
	if err != nil {
		return "", fmt.Errorf("reply to comment %d: %w", th.comment, err)
	}
	made := new(github.PullRequestComment)
	if _, err := c.Do(req, made); err != nil {
		return "", fmt.Errorf("reply to comment %d: %w", th.comment, err)
	}
	return made.GetHTMLURL(), nil
}

// firstOnPages reads the pages list serves, from the first, until one holds an item that matches, and gives that item.
func firstOnPages[T any](list func(page int) ([]T, *github.Response, error), match func(T) bool) (T, bool, error) {
	var none T
	for page := 1; page != 0; {
		items, resp, err := list(page)
		if err != nil {
			return none, false, err
		}
		for _, item := range items {
			if match(item) {
				return item, true, nil
			}
		}
		page = resp.NextPage
	}
	return none, false, nil
}

func wrapIf(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// replyError is GitHub's refusal of a reply in words a person reads: a 404 says the comment or the pull request is gone.
func replyError(ctx context.Context, err error) error {
	if resp, _ := answerOf(err); resp != nil && resp.StatusCode == http.StatusNotFound && ctx.Err() == nil {
		return &domain.SourceError{Reason: "GitHub has no such comment or pull request now: it may have been deleted", Err: err}
	}
	return sourceError(ctx, err)
}

// Acknowledge reacts with eyes on the comment o names, as the App, when the installation's permissions let it: Issues
// write for a comment in the conversation, Pull requests write for one on a line. Without them it calls nothing, and the
// reply is the acknowledgement.
func (a *Adapter) Acknowledge(ctx context.Context, o domain.Origin) error {
	th, err := threadOf(o)
	if err != nil {
		return err
	}
	inst, _, err := a.apps.Apps.GetRepositoryInstallation(ctx, th.owner, th.name)
	if err != nil {
		return fmt.Errorf("find the installation on %s/%s: %w", th.owner, th.name, sourceError(ctx, err))
	}
	may := inst.GetPermissions().GetIssues()
	if th.onLine {
		may = inst.GetPermissions().GetPullRequests()
	}
	if may != "write" {
		return nil
	}
	c, err := a.forInstallation(inst.GetID())
	if err != nil {
		return err
	}
	if th.onLine {
		_, _, err = c.Reactions.CreatePullRequestCommentReaction(ctx, th.owner, th.name, th.comment, "eyes")
	} else {
		_, _, err = c.Reactions.CreateIssueCommentReaction(ctx, th.owner, th.name, th.comment, "eyes")
	}
	if err != nil {
		return fmt.Errorf("react to comment %d: %w", th.comment, sourceError(ctx, err))
	}
	return nil
}
