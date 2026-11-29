package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// grant is what a token may do, and how a person reads it.
type grant struct {
	perms github.InstallationPermissions
	text  string
}

// taskPermissions are what a task's token may do: push branches, and open, edit and comment on pull requests. It
// cannot administer the repository. A pull request comment takes pull_requests: write, so issues is not asked.
var taskPermissions = grant{github.InstallationPermissions{
	Contents: github.Ptr("write"), PullRequests: github.Ptr("write"),
}, "contents and pull requests: write"}

// readPermissions are what a token that only reads a repository may do.
var readPermissions = grant{github.InstallationPermissions{Contents: github.Ptr("read")}, "contents: read"}

// TaskToken mints an installation token limited to the one repository, owner/name, with taskPermissions.
func (a *Adapter) TaskToken(ctx context.Context, repo string) (string, time.Time, error) {
	return a.token(ctx, repo, taskPermissions)
}

// ReadToken mints an installation token limited to the one repository, owner/name, that can only read its contents.
func (a *Adapter) ReadToken(ctx context.Context, repo string) (string, time.Time, error) {
	return a.token(ctx, repo, readPermissions)
}

func (a *Adapter) token(ctx context.Context, repo string, g grant) (string, time.Time, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", time.Time{}, fmt.Errorf("%q is not owner/name", repo)
	}
	inst, resp, err := a.apps.Apps.GetRepositoryInstallation(ctx, owner, name)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return "", time.Time{}, &domain.RefusedError{Reason: fmt.Sprintf("the GitHub App is not installed on %s, or cannot see %s: "+
				"install it on %s with access to that repository, or remove the repository from the allowed list", owner, repo, owner)}
		}
		return "", time.Time{}, fmt.Errorf("find the installation on %s: %w", repo, err)
	}
	tr := ghinstallation.NewFromAppsTransport(a.atr, inst.GetID())
	tr.InstallationTokenOptions = &github.InstallationTokenOptions{Repositories: []string{name}, Permissions: &g.perms}
	token, err := tr.Token(ctx)
	if refused := refusal(err); refused != "" {
		return "", time.Time{}, &domain.RefusedError{Reason: fmt.Sprintf("GitHub would not mint a token for %s (%s): "+
			"grant the App's installation on %s %s on that repository, or remove the repository from the allowed list", repo, refused, owner, g.text)}
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("mint a token for %s: %w", repo, err)
	}
	expires, _, err := tr.Expiry()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("expiry of the token for %s: %w", repo, err)
	}
	return token, expires, nil
}

// refusal is GitHub's status and message when it answered the token request with a 4xx, and empty otherwise.
func refusal(err error) string {
	var h *ghinstallation.HTTPError
	if !errors.As(err, &h) || h.Response == nil || h.Response.StatusCode/100 != 4 {
		return ""
	}
	defer func() { _ = h.Response.Body.Close() }()
	var body struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(h.Response.Body, 4<<10)).Decode(&body)
	return strings.TrimSpace(h.Response.Status + " " + body.Message)
}
