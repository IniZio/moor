package main

import (
	"context"
	"errors"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func (h *fakeHost) StopBox(_ context.Context, f wire.Fence, name domain.BoxName) error {
	_, err := h.setBox(f, name, "exited")
	return err
}

func (h *fakeHost) StartBox(_ context.Context, f wire.Fence, name domain.BoxName) (bool, error) {
	return h.setBox(f, name, "running")
}

func (h *fakeHost) setBox(f wire.Fence, name domain.BoxName, state string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held, ok := h.tasks[f.Task]
	if !ok {
		return false, errors.New("fake host: no such task")
	}
	held.Parts = slices.Clone(held.Parts)
	h.tasks[held.Fence.Task] = held
	for i, p := range held.Parts {
		if p.Name == name.Part() && p.State != state {
			held.Parts[i].State = state
			h.flips++
			return true, nil
		}
	}
	return false, nil
}

func (h *fakeHost) boxFlips() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.flips
}
