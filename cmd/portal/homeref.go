package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/IniZio/moor/internal/adapter/githome"
)

var fullHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// treeAt is every file of the home at ref by path with its blob hash, or of the copy the replica holds for no ref.
func (h *homeRepo) treeAt(ctx context.Context, ref string) (map[string]string, error) {
	if ref == "" {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.snap == nil {
			return nil, errors.New("the team home has not been fetched yet")
		}
		return h.snap.Tree, nil
	}
	snap, err := h.snapshotAt(ctx, ref)
	return snap.Tree, err
}

func (h *homeRepo) snapshotAt(ctx context.Context, ref string) (githome.Snapshot, error) {
	r := githome.Remote{Branch: ref}
	if fullHash.MatchString(ref) {
		r = githome.Remote{Commit: ref}
	}
	snap, err := h.snapshot(ctx, r)
	if err != nil {
		return snap, fmt.Errorf("the team home at %s: %w", ref, err)
	}
	h.hold(ctx, snap)
	return snap, nil
}
