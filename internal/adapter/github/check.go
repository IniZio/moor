package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

func (*Adapter) CheckTarget(ev domain.Event) (domain.CheckTarget, bool) {
	c, ok := prEventFrom(ev)
	repo, _, _ := strings.Cut(string(ev.Group), "#")
	if !ok || ev.Source != Source || c.PullRequest.Head.SHA == "" || !strings.Contains(repo, "/") {
		return domain.CheckTarget{}, false
	}
	return domain.CheckTarget{Repo: repo, Rev: domain.Revision(c.PullRequest.Head.SHA)}, true
}

func (a *Adapter) FindCheck(ctx context.Context, t domain.CheckTarget, c domain.Check) (string, bool, error) {
	owner, name, client, err := a.checkClient(ctx, t)
	if err != nil {
		return "", false, err
	}
	opts := &github.ListCheckRunsOptions{CheckName: &c.Name, Filter: github.Ptr("all"), ListOptions: github.ListOptions{PerPage: 100}}
	for {
		runs, resp, err := client.Checks.ListCheckRunsForRef(ctx, owner, name, string(t.Rev), opts)
		if err != nil {
			return "", false, checkError("list the checks of", t, err)
		}
		if id, ok := withExternalID(runs.CheckRuns, c.ExternalID); ok {
			return id, true, nil
		}
		if resp.NextPage == 0 {
			return "", false, nil
		}
		opts.Page = resp.NextPage
	}
}

func withExternalID(runs []*github.CheckRun, externalID string) (string, bool) {
	i := slices.IndexFunc(runs, func(r *github.CheckRun) bool { return r.GetExternalID() == externalID })
	if i < 0 {
		return "", false
	}
	return strconv.FormatInt(runs[i].GetID(), 10), true
}

func (a *Adapter) CreateCheck(ctx context.Context, t domain.CheckTarget, c domain.Check) (string, error) {
	owner, name, client, err := a.checkClient(ctx, t)
	if err != nil {
		return "", err
	}
	opts := github.CreateCheckRunOptions{Name: c.Name, HeadSHA: string(t.Rev), ExternalID: &c.ExternalID, Status: github.Ptr(checkStatus(c))}
	if u := detailsURL(c); u != "" {
		opts.DetailsURL = &u
	}
	if c.Finished {
		opts.Conclusion = github.Ptr(string(c.Conclusion))
		opts.Output = checkOutput(c)
	}
	run, _, err := client.Checks.CreateCheckRun(ctx, owner, name, opts)
	if err != nil {
		return "", checkError("create the check on", t, err)
	}
	return strconv.FormatInt(run.GetID(), 10), nil
}

func (a *Adapter) UpdateCheck(ctx context.Context, t domain.CheckTarget, id string, c domain.Check) error {
	owner, name, client, err := a.checkClient(ctx, t)
	if err != nil {
		return err
	}
	var n int64
	if _, err := fmt.Sscan(id, &n); err != nil {
		return fmt.Errorf("check id %q: %w", id, err)
	}
	opts := github.UpdateCheckRunOptions{Name: c.Name, Status: github.Ptr(checkStatus(c))}
	if u := detailsURL(c); u != "" {
		opts.DetailsURL = &u
	}
	if c.Finished {
		opts.Conclusion = github.Ptr(string(c.Conclusion))
		opts.Output = checkOutput(c)
	}
	if _, _, err := client.Checks.UpdateCheckRun(ctx, owner, name, n, opts); err != nil {
		return checkError("change the check on", t, err)
	}
	return nil
}

func (a *Adapter) checkClient(ctx context.Context, t domain.CheckTarget) (owner, name string, c *github.Client, err error) {
	owner, name, ok := strings.Cut(t.Repo, "/")
	if !ok {
		return "", "", nil, fmt.Errorf("%q is not owner/name", t.Repo)
	}
	c, err = a.forRepo(ctx, owner, name)
	return owner, name, c, err
}

func checkStatus(c domain.Check) string {
	if c.Finished {
		return "completed"
	}
	return "in_progress"
}

func checkOutput(c domain.Check) *github.CheckRunOutput {
	return &github.CheckRunOutput{Title: &c.Title, Summary: &c.Title}
}

// detailsURL is the result page when it is a web address, and else the run page, since GitHub refuses the call for a
// link it cannot use.
func detailsURL(c domain.Check) string {
	if u := webURL(c.ResultURL); u != "" {
		return u
	}
	return webURL(c.RunURL)
}

// checkError names what failed and, for a refusal, the permission the App most likely lacks, since that is what an
// owner has to change.
func checkError(what string, t domain.CheckTarget, err error) error {
	var gh *github.ErrorResponse
	if errors.As(err, &gh) && gh.Response != nil && gh.Response.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%s %s at %s: %w (the GitHub App needs the checks: write permission)", what, t.Repo, t.Rev.Short(), err)
	}
	return fmt.Errorf("%s %s at %s: %w", what, t.Repo, t.Rev.Short(), err)
}
