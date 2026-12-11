package github

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"golang.org/x/sync/errgroup"

	"github.com/IniZio/moor/internal/domain"
)

// evidenceRef is the hidden ref that holds one saved task's pictures for one pull request. It sits under refs/moor/,
// outside every branch and tag, so a clone does not fetch it; each saved task has its own, so two tasks answering the
// same pull request never write the same ref. The spec's name is hashed, since a name may hold what a ref may not.
func evidenceRef(number int, spec domain.SpecName) string {
	sum := sha256.Sum256([]byte(spec))
	return fmt.Sprintf("refs/moor/evidence/pr-%d/%x", number, sum[:8])
}

// StorePictures pushes the pictures as one commit with no parents to the saved task's evidence ref in the pull request's
// repository, and gives the address each picture shows from, by its path. Only people who can read the repository can see
// them. A refusal for the App's permissions wraps domain.ErrNoContentsWrite.
func (a *Adapter) StorePictures(ctx context.Context, t domain.DeliveryTarget, spec domain.SpecName, files []domain.PictureFile) (map[string]string, error) {
	owner, name, number, err := place(t)
	if err != nil {
		return nil, err
	}
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return nil, sourceError(ctx, err)
	}
	var commit, base string
	calls, calling := errgroup.WithContext(ctx)
	calls.Go(func() (err error) {
		commit, err = pushPictures(calling, c, gitURL(a.base, owner, name), evidenceRef(number, spec), files, fmt.Sprintf("moor: pictures of %s for pull request #%d", spec, number))
		return err
	})
	calls.Go(func() error {
		repo, _, err := c.Repositories.Get(calling, owner, name)
		base = repo.GetHTMLURL()
		return err //nolint:wrapcheck // picturesError names the repository
	})
	if err := calls.Wait(); err != nil {
		return nil, picturesError(owner, name, sourceError(ctx, err))
	}
	if base == "" {
		return nil, fmt.Errorf("%s/%s has no address to show its pictures from", owner, name)
	}
	shown := make(map[string]string, len(files))
	for _, f := range files {
		shown[f.Path] = base + "/blob/" + commit + "/" + escapePath(f.Path) + "?raw=true"
	}
	return shown, nil
}

func picturesError(owner, name string, err error) error {
	if resp, _ := answerOf(err); errors.Is(err, transport.ErrAuthorizationFailed) || (resp != nil && resp.StatusCode == http.StatusForbidden) {
		return fmt.Errorf("%w on %s/%s to show pictures in the comment", domain.ErrNoContentsWrite, owner, name)
	}
	return fmt.Errorf("store the pictures on %s/%s: %w", owner, name, err)
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
