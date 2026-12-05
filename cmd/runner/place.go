package main

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/runner"
)

// Place writes the repository's files from its mirror into the task's work tree.
func (h host) Place(ctx context.Context, p runner.Place) (string, error) {
	got, err := h.d.Place(ctx, keyOf(p.Fence), images(p.Images), docker.Place{Repo: p.Repo, Dir: p.Dir, Commit: p.Commit, Files: p.Files})
	if err != nil {
		return "", fmt.Errorf("before the Box: %w", err)
	}
	return got, nil
}
