package github

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/go-github/v88/github"
)

// Change is files committed as the App to Branch, started at the head of Base, and the pull request from it.
// A file's BaseBlob is the text it was edited from, empty for a new file; GitHub refuses it once the file moved on.
type Change struct {
	Branch, Base, Title, Body string
	Files                     []ChangeFile
}

// ChangeFile is a file's new text, or Gone to delete it.
type ChangeFile struct {
	Path, Text, BaseBlob string
	Gone                 bool
}

func commitFile(ctx context.Context, client *github.Client, owner, name string, c Change, f ChangeFile) error {
	opts := &github.RepositoryContentFileOptions{Message: &c.Title, Content: []byte(f.Text), Branch: &c.Branch}
	if f.BaseBlob != "" {
		opts.SHA = &f.BaseBlob
	}
	write := client.Repositories.UpdateFile
	if f.Gone {
		opts.Content, write = nil, client.Repositories.DeleteFile
	}
	if _, _, err := write(ctx, owner, name, f.Path, opts); err != nil {
		return writeRefusal(fmt.Sprintf("commit %s to %s of %s/%s", f.Path, c.Branch, owner, name), err)
	}
	return nil
}

// appRepo is the client of repo, owner/name, as the App's installation.
func (a *Adapter) appRepo(ctx context.Context, repo string) (*github.Client, string, string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, "", "", fmt.Errorf("%q is not owner/name", repo)
	}
	client, err := a.forRepo(ctx, owner, name)
	return client, owner, name, err
}

// PushChange commits the change's files to its branch of repo, owner/name, as the App's installation.
func (a *Adapter) PushChange(ctx context.Context, repo string, c Change) error {
	client, owner, name, err := a.appRepo(ctx, repo)
	if err != nil {
		return err
	}
	return pushChange(ctx, client, owner, name, c)
}

func pushChange(ctx context.Context, client *github.Client, owner, name string, c Change) error {
	if err := startBranch(ctx, client, owner, name, c.Branch, c.Base); err != nil {
		return err
	}
	for _, f := range c.Files {
		if err := commitFile(ctx, client, owner, name, c, f); err != nil {
			return err
		}
	}
	return nil
}

// MergeBranch merges head into base of repo, owner/name, as the App's installation.
func (a *Adapter) MergeBranch(ctx context.Context, repo, base, head, message string) error {
	client, owner, name, err := a.appRepo(ctx, repo)
	if err != nil {
		return err
	}
	if _, _, err := client.Repositories.Merge(ctx, owner, name, &github.RepositoryMergeRequest{Base: &base, Head: &head, CommitMessage: &message}); err != nil {
		return writeRefusal(fmt.Sprintf("merge %s into %s of %s", head, base, repo), err)
	}
	return nil
}

// DeleteBranch deletes the branch of repo, owner/name, as the App's installation.
func (a *Adapter) DeleteBranch(ctx context.Context, repo, branch string) error {
	client, owner, name, err := a.appRepo(ctx, repo)
	if err != nil {
		return err
	}
	if _, err := client.Git.DeleteRef(ctx, owner, name, "heads/"+branch); err != nil {
		return writeRefusal(fmt.Sprintf("delete %s of %s", branch, repo), err)
	}
	return nil
}

// OpenChange makes the change on repo, owner/name, as the App's installation, and gives its pull request's page.
func (a *Adapter) OpenChange(ctx context.Context, repo string, c Change) (string, error) {
	client, owner, name, err := a.appRepo(ctx, repo)
	if err != nil {
		return "", err
	}
	if err := pushChange(ctx, client, owner, name, c); err != nil {
		return "", err
	}
	pr, _, err := client.PullRequests.Create(ctx, owner, name, &github.NewPullRequest{Title: &c.Title, Head: &c.Branch, Base: &c.Base, Body: &c.Body})
	if err != nil {
		return "", writeRefusal(fmt.Sprintf("open a pull request from %s to %s of %s", c.Branch, c.Base, repo), err)
	}
	return pr.GetHTMLURL(), nil
}
