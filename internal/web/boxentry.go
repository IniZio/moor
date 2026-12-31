package web

import (
	"context"
	"fmt"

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
