package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

func (h *fakeHost) Checkout(ctx context.Context, c runner.Checkout) (runner.CheckedOut, error) {
	if c.Reader != nil {
		return h.gatedReader(ctx, c)
	}
	if h.checkoutBegun != nil {
		h.checkoutBegun <- struct{}{}
	}
	if h.checkoutGate != nil {
		select {
		case <-h.checkoutGate:
		case <-ctx.Done():
			return runner.CheckedOut{}, fmt.Errorf("fake host: %w", ctx.Err())
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checkouts = append(h.checkouts, c)
	if h.refuseCheckout != "" && c.Guard {
		return runner.CheckedOut{}, &domain.StartRefusedError{Reason: h.refuseCheckout}
	}
	if h.failCheckout != "" {
		return runner.CheckedOut{}, errors.New(h.failCheckout)
	}
	tree := c.Task + "/" + c.Dir
	kept := h.trees[tree]
	if h.trees == nil {
		h.trees = map[string]bool{}
	}
	h.trees[tree] = true
	if c.Ref != "" {
		return runner.CheckedOut{What: strings.TrimPrefix(c.Ref, "refs/") + " at " + c.Commit, Kept: kept}, nil
	}
	return runner.CheckedOut{What: "main at " + fakeCommit, Head: fakeHead, Kept: kept}, nil
}

func (h *fakeHost) readerCheckout(c runner.Checkout) (runner.CheckedOut, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.readers = append(h.readers, c)
	if h.failReader != "" {
		return runner.CheckedOut{}, errors.New(h.failReader)
	}
	var mc domain.MirrorCheckout
	if c.Reader.Mirror != (domain.Repo{}) {
		mc = fakeMirrorCheckout()
		if h.mirrorCheckout != (domain.MirrorCheckout{}) {
			mc = h.mirrorCheckout
		}
	}
	return runner.CheckedOut{What: "main at " + fakeCommit, Head: fakeHead, Mirror: mc}, nil
}

func (h *fakeHost) askedReaders() []runner.Checkout {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runner.Checkout(nil), h.readers...)
}
