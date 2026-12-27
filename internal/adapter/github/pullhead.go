package github

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// PullHead reads the head of pull request number on repo for a task a mention starts there: its ref and commit, whether
// it lives on a fork, and, for a fork, whether the pull request's author may write to the repository.
func (a *Adapter) PullHead(ctx context.Context, repo domain.Repo, number int) (domain.PullHead, error) {
	owner, name, _ := strings.Cut(string(repo.Path), "/")
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return domain.PullHead{}, err
	}
	pr, _, err := c.PullRequests.Get(ctx, owner, name, number)
	if err != nil {
		return domain.PullHead{}, fmt.Errorf("fetch pull request %s#%d: %w", repo, number, err)
	}
	h := domain.PullHead{
		Ref: "refs/pull/" + strconv.Itoa(number) + "/head", Commit: domain.Commit(pr.GetHead().GetSHA()),
		Fork: !strings.EqualFold(pr.GetHead().GetRepo().GetFullName(), pr.GetBase().GetRepo().GetFullName()),
	}
	if h.Fork {
		h.AuthorWrites, err = a.canWrite(ctx, owner, name, pr.GetUser().GetLogin())
	}
	return h, err
}
