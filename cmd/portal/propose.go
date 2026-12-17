package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
)

// proposer opens a task's proposed change of the organisation's home and gives its branch and page, and settles a branch
// that has no page: merged into the home's branch, or deleted.
type proposer interface {
	propose(ctx context.Context, t domain.Task, in domain.Ask, files []domain.ProposedFile) (branch, page string, err error)
	settle(ctx context.Context, branch string, merge bool) error
}

// homeProposals opens a proposed change as the App, each file over its text at the home commit the task started from.
type homeProposals struct {
	home *homeRepo
	hub  *githubApp
}

// homeProposer is the proposer of a home fetched from a repository, and nil for a folder or no home.
func homeProposer(specs homeSource, hub *githubApp) proposer {
	h, ok := specs.(*homeRepo)
	if !ok {
		return nil
	}
	return homeProposals{home: h, hub: hub}
}

func (p homeProposals) propose(ctx context.Context, t domain.Task, in domain.Ask, files []domain.ProposedFile) (string, string, error) {
	a, err := p.hub.adapter(ctx)
	if err != nil {
		return "", "", err
	}
	repo := string(p.home.repo.Path)
	base, err := p.base(ctx, a)
	if err != nil {
		return "", "", err
	}
	from := t.HomeCommit
	if from == "" {
		from = domain.Commit(base)
	}
	title, _, _ := strings.Cut(strings.TrimSpace(in.Text), "\n")
	change := github.Change{
		Branch: "moor/task-" + string(t.ID) + "-" + in.Key[:min(len(in.Key), 8)], Base: base, Title: title,
		Body: in.Text + "\n\nProposed by the agent of task " + string(t.ID) + " from home commit " + from.Short() + ".",
	}
	if change.Files, err = overBase(ctx, a, repo, from, files); err != nil {
		return "", "", err
	}
	page, err := a.OpenChange(ctx, repo, change)
	if err != nil {
		return "", "", fmt.Errorf("open the change on %s: %w", repo, err)
	}
	return change.Branch, page, nil
}

func (p homeProposals) settle(ctx context.Context, branch string, merge bool) error {
	a, err := p.hub.adapter(ctx)
	if err != nil {
		return err
	}
	repo := string(p.home.repo.Path)
	if !merge {
		return a.DeleteBranch(ctx, repo, branch) //nolint:wrapcheck // the adapter names the branch
	}
	base, err := p.base(ctx, a)
	if err != nil {
		return err
	}
	return a.MergeBranch(ctx, repo, base, branch, "Merge "+branch) //nolint:wrapcheck // the adapter names the branch
}

// base is the home's branch the portal follows, else its default one.
func (p homeProposals) base(ctx context.Context, a *github.Adapter) (string, error) {
	if base := p.home.followed(); base != "" {
		return base, nil
	}
	base, err := a.DefaultBranch(ctx, string(p.home.repo.Path))
	if err != nil {
		return "", fmt.Errorf("the default branch of the organisation home: %w", err)
	}
	return base, nil
}

// overBase gives each file the blob it had at commit from, so the forge refuses a file that moved on since.
func overBase(ctx context.Context, a *github.Adapter, repo string, from domain.Commit, files []domain.ProposedFile) ([]github.ChangeFile, error) {
	out := make([]github.ChangeFile, 0, len(files))
	for _, f := range files {
		old, err := a.FileAt(ctx, repo, from, f.Path)
		if err != nil {
			return nil, fmt.Errorf("read %s of the organisation home: %w", f.Path, err)
		}
		cf := github.ChangeFile{Path: f.Path, Text: f.Text}
		if old != nil {
			cf.BaseBlob = gitBlob(string(old))
		}
		out = append(out, cf)
	}
	return out, nil
}
