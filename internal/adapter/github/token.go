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

// TaskToken is MintTask's token and when it expires.
func (a *Adapter) TaskToken(ctx context.Context, repo string, scope domain.ForgeScope) (string, time.Time, error) {
	v, err := a.MintTask(ctx, repo, scope)
	return v.Value, v.Expires, err
}

// MintTask mints an installation token limited to the one repository, owner/name, that asks the areas of scope: every
// required area, and each optional one only where the installation holds it at that level or higher. The token's Lack
// names the optional areas it went without. A scope that asks nothing gets no token.
func (a *Adapter) MintTask(ctx context.Context, repo string, scope domain.ForgeScope) (domain.CredentialValue, error) {
	if scope.None() {
		return domain.CredentialValue{}, fmt.Errorf("a token for %s that asks nothing: %w", repo, domain.ErrNotFound)
	}
	return a.token(ctx, repo, scope)
}

// ReadToken mints an installation token limited to the one repository, owner/name, that can only read its contents.
func (a *Adapter) ReadToken(ctx context.Context, repo string) (string, time.Time, error) {
	v, err := a.token(ctx, repo, domain.ForgeScope{Contents: domain.AccessRead})
	return v.Value, v.Expires, err
}

// grantOf asks the areas of scope of an installation that holds held: all its required areas, each optional area it
// holds at that level or higher, and none other. The optional areas it leaves out are its second result.
func grantOf(s domain.ForgeScope, held *github.InstallationPermissions) (grant, []domain.AreaAsk) {
	var perms github.InstallationPermissions
	var asked, left []domain.AreaAsk
	for _, k := range s.Asks() {
		if k.Area.Optional() && !heldAt(held, k.Area).Covers(k.Access) {
			left = append(left, k)
			continue
		}
		*slot(&perms, k.Area) = github.Ptr(string(k.Access))
		asked = append(asked, k)
	}
	return grant{perms, domain.AsksText(asked)}, left
}

// heldAt is the level the installation holds area at, none when it holds no such permission.
func heldAt(held *github.InstallationPermissions, area domain.Area) domain.AreaAccess {
	if p := *slot(held, area); p != nil {
		return domain.AreaAccess(*p)
	}
	return ""
}

// slot is the field of p that GitHub names area by.
func slot(p *github.InstallationPermissions, area domain.Area) **string {
	switch area {
	case domain.AreaContents:
		return &p.Contents
	case domain.AreaPullRequests:
		return &p.PullRequests
	case domain.AreaChecks:
		return &p.Checks
	case domain.AreaStatuses:
		return &p.Statuses
	case domain.AreaAlerts:
		return &p.VulnerabilityAlerts
	}
	return new(*string)
}

func (a *Adapter) token(ctx context.Context, repo string, scope domain.ForgeScope) (domain.CredentialValue, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return domain.CredentialValue{}, fmt.Errorf("%q is not owner/name", repo)
	}
	inst, resp, err := a.apps.Apps.GetRepositoryInstallation(ctx, owner, name)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return domain.CredentialValue{}, &domain.RefusedError{Reason: fmt.Sprintf("the GitHub App is not installed on %s, or cannot see %s: "+
				"an organisation owner of %s can add it by installing the App with access to that repository", owner, repo, owner)}
		}
		return domain.CredentialValue{}, fmt.Errorf("find the installation on %s: %w", repo, err)
	}
	held := inst.GetPermissions()
	if held == nil {
		held = &github.InstallationPermissions{}
	}
	g, left := grantOf(scope, held)
	tr := ghinstallation.NewFromAppsTransport(a.ownAppsTransport(), inst.GetID())
	tr.InstallationTokenOptions = &github.InstallationTokenOptions{Repositories: []string{name}, Permissions: &g.perms}
	token, err := tr.Token(ctx)
	if refused := refusal(err); refused != "" {
		return domain.CredentialValue{}, &domain.RefusedError{Reason: fmt.Sprintf("GitHub would not mint a token for %s (%s): "+
			"an organisation owner can grant the App's installation on %s %s on that repository", repo, refused, owner, g.text)}
	}
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("mint a token for %s: %w", repo, err)
	}
	expires, _, err := tr.Expiry()
	if err != nil {
		return domain.CredentialValue{}, fmt.Errorf("expiry of the token for %s: %w", repo, err)
	}
	return domain.CredentialValue{Value: token, Expires: expires, Lack: domain.Lack{Repo: domain.Repo{Host: domain.DefaultRepoHost, Path: domain.RepoPath(repo)}, Areas: left}}, nil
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
