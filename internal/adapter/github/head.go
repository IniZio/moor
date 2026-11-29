package github

import (
	"context"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// DefaultHead reads the repository's default branch, owner/name, its head commit and the blob ids of the files there
// that keep matches, with no checkout. A tree too large for one answer is an error, since part of it would give a
// key that misses files.
func (a *Adapter) DefaultHead(ctx context.Context, repo string, keep func(path string) bool) (domain.WarmHead, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return domain.WarmHead{}, fmt.Errorf("%q is not owner/name", repo)
	}
	c, err := a.forRepo(ctx, owner, name)
	if err != nil {
		return domain.WarmHead{}, err
	}
	r, _, err := c.Repositories.Get(ctx, owner, name)
	if err != nil {
		return domain.WarmHead{}, fmt.Errorf("read %s: %w", repo, err)
	}
	b, _, err := c.Repositories.GetBranch(ctx, owner, name, r.GetDefaultBranch(), 1)
	if err != nil {
		return domain.WarmHead{}, fmt.Errorf("read the branch %s of %s: %w", r.GetDefaultBranch(), repo, err)
	}
	head := domain.WarmHead{Branch: r.GetDefaultBranch(), Commit: domain.Commit(b.GetCommit().GetSHA())}
	tree, _, err := c.Git.GetTree(ctx, owner, name, string(head.Commit), true)
	switch {
	case err != nil:
		return domain.WarmHead{}, fmt.Errorf("read the files of %s at %s: %w", repo, head.Commit.Short(), err)
	case tree.GetTruncated():
		return domain.WarmHead{}, fmt.Errorf("the files of %s at %s are too many for one read of its tree", repo, head.Commit.Short())
	}
	for _, e := range tree.Entries {
		if e.GetType() == "blob" && keep(e.GetPath()) {
			head.Files = append(head.Files, domain.DepFile{Path: e.GetPath(), Blob: e.GetSHA()})
		}
	}
	return head, nil
}
