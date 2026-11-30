package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// DefaultCommit reads the head commit of the default branch of repo, owner/name, with a token that only reads repo. An
// empty repository has none, and gives an empty commit.
func (a *Adapter) DefaultCommit(ctx context.Context, repo string) (domain.Commit, error) {
	c, owner, name, err := a.reader(ctx, repo)
	if err != nil {
		return "", err
	}
	sha, resp, err := c.Repositories.GetCommitSHA1(ctx, owner, name, "HEAD", "")
	switch {
	case resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("read the default branch head of %s: %w", repo, err)
	}
	return domain.Commit(sha), nil
}

// FileAt reads the file at path of repo, owner/name, at commit through the contents API, with a token that only reads
// repo. A file that is not there gives nil.
func (a *Adapter) FileAt(ctx context.Context, repo string, commit domain.Commit, path string) ([]byte, error) {
	c, owner, name, err := a.reader(ctx, repo)
	if err != nil {
		return nil, err
	}
	f, _, resp, err := c.Repositories.GetContents(ctx, owner, name, path, &github.RepositoryContentGetOptions{Ref: string(commit)})
	switch {
	case resp != nil && resp.StatusCode == http.StatusNotFound:
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read %s of %s at %s: %w", path, repo, commit.Short(), err)
	case f == nil:
		return nil, fmt.Errorf("%s of %s at %s is not a file", path, repo, commit.Short())
	}
	text, err := f.GetContent()
	if err != nil {
		return nil, fmt.Errorf("decode %s of %s: %w", path, repo, err)
	}
	return []byte(text), nil
}

// reader is the client that acts with a token limited to reading the one repository, kept for the next ask.
func (a *Adapter) reader(ctx context.Context, repo string) (*github.Client, string, string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, "", "", fmt.Errorf("%q is not owner/name", repo)
	}
	key := strings.ToLower(repo)
	if c, ok := a.readers.Load(key); ok {
		if client, ok := c.(*github.Client); ok {
			return client, owner, name, nil
		}
	}
	inst, resp, err := a.apps.Apps.GetRepositoryInstallation(ctx, owner, name)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return nil, "", "", fmt.Errorf("%s: %w", repo, errNoInstallation)
		}
		return nil, "", "", fmt.Errorf("find the installation on %s: %w", repo, err)
	}
	tr := ghinstallation.NewFromAppsTransport(a.ownAppsTransport(), inst.GetID())
	tr.InstallationTokenOptions = &github.InstallationTokenOptions{Repositories: []string{name}, Permissions: &readPermissions.perms}
	c, err := a.newClient(tr)
	if err != nil {
		return nil, "", "", err
	}
	a.readers.Store(key, c)
	return c, owner, name, nil
}
