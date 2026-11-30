package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

var _ domain.RepositoryLister = (*Adapter)(nil)

// listPage is the most GitHub gives in one page.
const listPage = 100

// Repositories lists the repositories the App is installed on, over every installation it has. A suspended
// installation gives none. It makes no retry and keeps no answer, so a failure comes back with GitHub's own error.
func (a *Adapter) Repositories(ctx context.Context) ([]domain.Repo, error) {
	var out []domain.Repo
	for inst, err := range a.apps.Apps.ListInstallationsIter(ctx, &github.ListOptions{PerPage: listPage}) {
		if err != nil {
			return nil, fmt.Errorf("list the App's installations: %w", err)
		}
		if inst.SuspendedAt != nil {
			continue
		}
		repos, err := a.installationRepositories(ctx, inst)
		if err != nil {
			return nil, err
		}
		out = append(out, repos...)
	}
	return out, nil
}

// ListFailure words a failed Repositories for a person: why GitHub could not give the list, in a few words.
func ListFailure(err error) string {
	var limit *github.RateLimitError
	var abuse *github.AbuseRateLimitError
	var resp *github.ErrorResponse
	switch {
	case errors.As(err, &limit), errors.As(err, &abuse):
		return "GitHub could not be reached (rate limit)"
	case errors.As(err, &resp) && resp.Response != nil && resp.Response.StatusCode == http.StatusUnauthorized:
		return "GitHub could not be reached (bad credentials)"
	case errors.As(err, &resp) && resp.Response != nil:
		return fmt.Sprintf("GitHub could not be reached (%d %s)", resp.Response.StatusCode, resp.Message)
	}
	return "GitHub could not be reached (" + err.Error() + ")"
}

// installationRepositories lists the repositories one installation of the App can see.
func (a *Adapter) installationRepositories(ctx context.Context, inst *github.Installation) ([]domain.Repo, error) {
	owner := inst.GetAccount().GetLogin()
	c, err := a.forInstallation(inst.GetID())
	if err != nil {
		return nil, err
	}
	var out []domain.Repo
	for r, err := range c.Apps.ListReposIter(ctx, &github.ListOptions{PerPage: listPage}) {
		if err != nil {
			return nil, fmt.Errorf("list the repositories of the installation on %s: %w", owner, err)
		}
		repo, err := domain.ParseRepo(r.GetFullName())
		if err != nil {
			return nil, fmt.Errorf("the installation on %s lists a repository GitHub named oddly: %w", owner, err)
		}
		out = append(out, repo)
	}
	return out, nil
}
