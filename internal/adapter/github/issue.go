package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// IssueClosed reads whether issue n of repo, owner/name, is closed: as the App's installation on repo, or with no
// token when the App is not installed there, which reads a public repository's issue.
func (a *Adapter) IssueClosed(ctx context.Context, repo string, n int) (bool, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return false, fmt.Errorf("%q is not owner/name", repo)
	}
	c, err := a.forRepo(ctx, owner, name)
	if errors.Is(err, errNoInstallation) {
		c, err = a.newClient(http.DefaultTransport)
	}
	if err != nil {
		return false, err
	}
	issue, _, err := c.Issues.Get(ctx, owner, name, n)
	if err != nil {
		return false, fmt.Errorf("read issue %d of %s: %w", n, repo, err)
	}
	return issue.GetState() == "closed", nil
}
