package main

import (
	"context"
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
