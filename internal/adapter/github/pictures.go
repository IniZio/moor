package github

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/go-github/v88/github"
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

// StorePictures puts the pictures as one commit with no parents in the pull request's repository, moves the saved
// task's evidence ref to it, and gives the address each picture shows from, by its path. Only people who can read the
// repository can see them. A refusal for the App's permissions wraps domain.ErrNoContentsWrite.
func (a *Adapter) StorePictures(ctx context.Context, t domain.DeliveryTarget, spec domain.SpecName, files []domain.PictureFile) (map[string]string, error) {
	owner, name, number, err := place(t)
	if err != nil {
		return nil, err
	}
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return nil, sourceError(ctx, err)
	}
	commit, err := storeCommit(ctx, c, owner, name, files, fmt.Sprintf("moor: pictures of %s for pull request #%d", spec, number))
	if err == nil {
		err = moveRef(ctx, c, owner, name, evidenceRef(number, spec), commit.GetSHA())
	}
	if err != nil {
		return nil, picturesError(owner, name, sourceError(ctx, err))
	}
	base, found := strings.CutSuffix(commit.GetHTMLURL(), "/commit/"+commit.GetSHA())
	if !found {
		return nil, fmt.Errorf("the pictures' commit on %s/%s has no address: %q", owner, name, commit.GetHTMLURL())
	}
	shown := make(map[string]string, len(files))
	for _, f := range files {
		shown[f.Path] = base + "/blob/" + commit.GetSHA() + "/" + escapePath(f.Path) + "?raw=true"
	}
	return shown, nil
}

// picturesAtOnce bounds the pictures sent side by side. GitHub refuses an App past 100 requests at once, and a sweep
// makes 4 deliveries at once, so 8 leaves room for the rest of the portal.
const picturesAtOnce = 8

func storeCommit(ctx context.Context, c *github.Client, owner, name string, files []domain.PictureFile, message string) (*github.Commit, error) {
	entries := make([]*github.TreeEntry, len(files))
	blobs, sending := errgroup.WithContext(ctx)
	blobs.SetLimit(picturesAtOnce)
	for i, f := range files {
		blobs.Go(func() error {
			blob, _, err := c.Git.CreateBlob(sending, owner, name, github.Blob{Content: github.Ptr(base64.StdEncoding.EncodeToString(f.Body)), Encoding: github.Ptr("base64")})
			if err != nil {
				return fmt.Errorf("store %s: %w", f.Path, err)
			}
			entries[i] = &github.TreeEntry{Path: github.Ptr(f.Path), Mode: github.Ptr("100644"), Type: github.Ptr("blob"), SHA: blob.SHA}
			return nil
		})
	}
	if err := blobs.Wait(); err != nil {
		return nil, err //nolint:wrapcheck // each error names its picture
	}
	tree, _, err := c.Git.CreateTree(ctx, owner, name, "", entries)
	if err != nil {
		return nil, fmt.Errorf("store the pictures' tree: %w", err)
	}
	commit, _, err := c.Git.CreateCommit(ctx, owner, name, github.Commit{Message: github.Ptr(message), Tree: &github.Tree{SHA: tree.SHA}}, nil)
	if err != nil {
		return nil, fmt.Errorf("store the pictures' commit: %w", err)
	}
	return commit, nil
}

// moveRef points ref at sha, making it when it is not there yet. The commit has no parents, so the move is forced.
func moveRef(ctx context.Context, c *github.Client, owner, name, ref, sha string) error {
	_, resp, err := c.Git.UpdateRef(ctx, owner, name, ref, github.UpdateRef{SHA: sha, Force: github.Ptr(true)})
	if resp == nil || resp.StatusCode != http.StatusUnprocessableEntity {
		return wrapRef("move", ref, err)
	}
	_, _, err = c.Git.CreateRef(ctx, owner, name, github.CreateRef{Ref: ref, SHA: sha})
	return wrapRef("make", ref, err)
}

func wrapRef(verb, ref string, err error) error {
	if err != nil {
		return fmt.Errorf("%s %s: %w", verb, ref, err)
	}
	return nil
}

func picturesError(owner, name string, err error) error {
	var e *github.ErrorResponse
	if errors.As(err, &e) && e.Response != nil && e.Response.StatusCode == http.StatusForbidden {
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
