package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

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

// ListFailure words a failed Repositories for a person or an agent, in fixed words that say what to do next. GitHub's
// own text goes to the log alone.
func ListFailure(err error) string {
	const again = ". moor fetches the list again by itself"
	if wait, ok := rateLimited(err, time.Now()); ok {
		return limitWords(wait) + again
	}
	status, answered := statusOf(err)
	switch {
	case answered && status == http.StatusUnauthorized:
		return "GitHub refused the sign-in of the GitHub App. Check its App id and private key in Connections"
	case answered && status == http.StatusForbidden:
		return "GitHub refused the GitHub App permission to list repositories. An organisation owner can grant it in the settings of the App on GitHub"
	case answered && status == http.StatusNotFound:
		return "GitHub says the GitHub App is no longer installed on an account it listed. An organisation owner can install it again"
	case answered && slices.Contains([]int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout}, status),
		!answered && (brokeOff(err) || errors.Is(err, context.DeadlineExceeded)):
		return "moor could not reach GitHub" + again
	}
	return "moor could not get the list of repositories from GitHub. moor fetches it again by itself"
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
