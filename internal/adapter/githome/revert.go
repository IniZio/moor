package githome

import (
	"context"
	"fmt"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// RevertFile is a file as it was before a change: its text, or Gone for a file the change added. BaseBlob is the
// blob the change left, empty for a file it deleted.
type RevertFile struct {
	Path, Text, BaseBlob string
	Gone                 bool
}

// Revert fetches the commits from and to and gives each file that differs, as it is at from.
func Revert(ctx context.Context, r Remote, from, to string) ([]RevertFile, error) {
	before, err := treeAt(ctx, r, from)
	if err != nil {
		return nil, err
	}
	after, err := treeAt(ctx, r, to)
	if err != nil {
		return nil, err
	}
	changes, err := object.DiffTreeWithOptions(ctx, after, before, nil)
	if err != nil {
		return nil, fmt.Errorf("diff %s and %s: %w", from, to, err)
	}
	out := make([]RevertFile, 0, len(changes))
	for _, ch := range changes {
		f, err := revertOf(ch)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func treeAt(ctx context.Context, r Remote, commit string) (*object.Tree, error) {
	repo, err := fetchOne(ctx, r, commit, pinnedRef)
	if err != nil {
		return nil, fmt.Errorf("fetch commit %s of %s: %w", commit, r.URL, err)
	}
	c, err := repo.CommitObject(plumbing.NewHash(commit))
	if err != nil {
		return nil, fmt.Errorf("commit %s: %w", commit, err)
	}
	tree, err := c.Tree()
	if err != nil {
		return nil, fmt.Errorf("tree of %s: %w", commit, err)
	}
	return tree, nil
}

// revertOf reads a change from the newer tree back to the older one: its To side is the file as it was.
func revertOf(ch *object.Change) (RevertFile, error) {
	_, before, err := ch.Files()
	if err != nil {
		return RevertFile{}, fmt.Errorf("files of %s: %w", ch.From.Name, err)
	}
	f := RevertFile{Path: ch.To.Name}
	if ch.From.Name != "" {
		f.Path, f.BaseBlob = ch.From.Name, ch.From.TreeEntry.Hash.String()
	}
	if before == nil {
		f.Gone = true
		return f, nil
	}
	if f.Text, err = before.Contents(); err != nil {
		return RevertFile{}, fmt.Errorf("%s: %w", f.Path, err)
	}
	return f, nil
}
