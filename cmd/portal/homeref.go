package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/domain"
)

// tipTimeout bounds the read of the home's newest commit. GitHub gives a webhook's answer 10 seconds, and the start of
// the task it asks for is cut short with it.
const tipTimeout = 5 * time.Second

// newestHome asks the forge, since a push tells one replica alone. It is nil for a home that is no repository.
func newestHome(home skillSource) func(context.Context) (domain.Commit, error) {
	h, ok := home.(*homeRepo)
	if !ok {
		return nil
	}
	return h.newest
}

func (h *homeRepo) newest(ctx context.Context) (domain.Commit, error) {
	ctx, cancel := context.WithTimeout(ctx, tipTimeout)
	defer cancel()
	token, err := h.token(ctx, h.repo)
	if err != nil {
		return "", err
	}
	tip, err := githome.Tip(ctx, githome.Remote{URL: h.url(h.repo), Branch: h.branch, Token: token})
	return domain.Commit(tip), err
}

var fullHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// treeAt is every file of the home at ref by path with its blob hash, or of the copy the replica holds for no ref.
func (h *homeRepo) treeAt(ctx context.Context, ref string) (map[string]string, error) {
	if ref == "" {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.snap == nil {
			return nil, errors.New("the organisation home has not been fetched yet")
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
		return snap, fmt.Errorf("the organisation home at %s: %w", ref, err)
	}
	h.hold(ctx, snap)
	return snap, nil
}
