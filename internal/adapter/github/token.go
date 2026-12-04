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

// readPermissions are what a token that only reads a repository may do.
var readPermissions = grant{github.InstallationPermissions{Contents: github.Ptr("read")}, "contents: read"}

// TaskToken mints an installation token limited to the one repository, owner/name, that asks exactly the areas of
// scope. A scope that asks nothing gets no token.
func (a *Adapter) TaskToken(ctx context.Context, repo string, scope domain.ForgeScope) (string, time.Time, error) {
	if scope.None() {
		return "", time.Time{}, fmt.Errorf("a token for %s that asks nothing: %w", repo, domain.ErrNotFound)
	}
	return a.token(ctx, repo, grantOf(scope))
}

// grantOf asks the scope's areas, leaving out those it does not ask.
func grantOf(s domain.ForgeScope) grant {
	area := func(a domain.AreaAccess) *string {
		if a == "" {
			return nil
		}
		return github.Ptr(string(a))
	}
	return grant{github.InstallationPermissions{Contents: area(s.Contents), PullRequests: area(s.PullRequests)}, s.String()}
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
				"an organisation owner of %s can add it by installing the App with access to that repository", owner, repo, owner)}
		}
		return "", time.Time{}, fmt.Errorf("find the installation on %s: %w", repo, err)
	}
	tr := ghinstallation.NewFromAppsTransport(a.ownAppsTransport(), inst.GetID())
	tr.InstallationTokenOptions = &github.InstallationTokenOptions{Repositories: []string{name}, Permissions: &g.perms}
	token, err := tr.Token(ctx)
	if refused := refusal(err); refused != "" {
		return "", time.Time{}, &domain.RefusedError{Reason: fmt.Sprintf("GitHub would not mint a token for %s (%s): "+
			"an organisation owner can grant the App's installation on %s %s on that repository", repo, refused, owner, g.text)}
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
