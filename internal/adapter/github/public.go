package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/go-github/v88/github"
)

// Public tells whether GitHub serves repo, owner/name, to a caller with no token: a public repository. GitHub answers
// a private one as not found.
func (a *Adapter) Public(ctx context.Context, repo string) (bool, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return false, fmt.Errorf("%q is not owner/name", repo)
	}
	c, err := a.newClient(http.DefaultTransport)
	if err != nil {
		return false, err
	}
	r, _, err := c.Repositories.Get(ctx, owner, name)
	var e *github.ErrorResponse
	switch {
	case errors.As(err, &e) && e.Response != nil && e.Response.StatusCode == http.StatusNotFound:
		return false, nil
	case err != nil:
		return false, fmt.Errorf("read %s with no token: %w", repo, err)
	}
	return !r.GetPrivate(), nil
}
