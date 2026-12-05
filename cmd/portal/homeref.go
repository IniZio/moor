package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

var fullHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// TaskSpecsAt gives the specs of the home at ref, a branch or a whole hash, and keeps that commit behind the newest.
func (h *homeRepo) TaskSpecsAt(ctx context.Context, ref string) ([]domain.SpecFile, error) {
	snap, err := h.snapshotAt(ctx, ref)
	if err != nil {
		return nil, err
	}
	files, err := yamlfile.NewHome(snap.Files).TaskSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the team home at %s: %w", ref, err)
	}
	for i := range files {
		files[i].Commit = domain.Commit(snap.Commit)
	}
	return files, nil
}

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
