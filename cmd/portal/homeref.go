package main

import (
	"context"
	"fmt"
	"regexp"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// fullHash is a ref that names a commit by its whole hash rather than a branch.
var fullHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// TaskSpecsAt fetches the home at ref, a branch or a whole commit hash, and gives its specs at that commit. The
// commit is kept with the fetched ones, behind the newest, so a task started at it gets its skills and setup lines,
// and a task with no commit still gets the newest.
func (h *homeRepo) TaskSpecsAt(ctx context.Context, ref string) ([]domain.SpecFile, error) {
	r := githome.Remote{Branch: ref}
	if fullHash.MatchString(ref) {
		r = githome.Remote{Commit: ref}
	}
	snap, err := h.snapshot(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("the team home at %s: %w", ref, err)
	}
	h.hold(ctx, snap)
	files, err := yamlfile.NewHome(snap.Files).TaskSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the team home at %s: %w", ref, err)
	}
	for i := range files {
		files[i].Commit = domain.Commit(snap.Commit)
	}
	return files, nil
}
