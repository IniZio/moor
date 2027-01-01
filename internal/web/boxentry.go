package web

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// taskBox is the held Box t works in while its row names t, the zero Box for none.
func (s *server) taskBox(ctx context.Context, t domain.Task) (domain.Box, error) {
	if t.InBox == "" || s.deps.HeldBoxes == nil {
		return domain.Box{}, nil
	}
	all, err := s.deps.HeldBoxes.AllBoxes(ctx)
	if err != nil {
		return domain.Box{}, fmt.Errorf("find the Box of task %s: %w", t.ID, err)
	}
	for _, b := range all {
		if b.Key == t.InBox && b.Task == t.ID {
			return b, nil
		}
	}
	return domain.Box{}, nil
}

// boxAccess is who applies the proposal c of the lines of a Box, which it names: the person who made the Box alone.
func (s *server) boxAccess(ctx context.Context, t domain.Task, c domain.SpecChange) []string {
	name, maker := "the Box of task "+string(t.ID), t.StartedBy
	if key := c.BoxKey(); domain.IsHeldBox(key) {
		name, maker = "this Box", ""
		if b, ok := s.heldBox(ctx, key); ok {
			name, maker = "Box "+string(b.Name), b.Owner
		}
	}
	if maker == "" {
		return []string{"It gives this Box more access, so only the person who made the Box applies it."}
	}
	return []string{fmt.Sprintf("It gives %s more access, so only %s, who made it, applies it.", name, maker)}
}

// heldBox is the held Box of key, false when none is listed.
func (s *server) heldBox(ctx context.Context, key domain.TaskID) (domain.Box, bool) {
	if s.deps.HeldBoxes == nil {
		return domain.Box{}, false
	}
	all, err := s.deps.HeldBoxes.AllBoxes(ctx)
	if err != nil {
		return domain.Box{}, false
	}
	i := slices.IndexFunc(all, func(b domain.Box) bool { return b.Key == key })
	if i < 0 {
		return domain.Box{}, false
	}
	return all[i], true
}
