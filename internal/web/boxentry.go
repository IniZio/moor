package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"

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

// entersTaskBox is whether by may get a shell, a screen or an ssh connection into the Boxes of t: domain.ErrNotFound,
// as for a Box by cannot see, while t works in a held Box by does not own.
func (s *server) entersTaskBox(ctx context.Context, by domain.Person, t domain.Task) error {
	b, err := s.taskBox(ctx, t)
	if err != nil {
		return err
	}
	if err := b.EntersTask(by, t); err != nil {
		return fmt.Errorf("enter the Boxes of task %s: %w", t.ID, err)
	}
	return nil
}

// shutOut answers a person's door into the Boxes of the task r names as an unseen task's when they may not enter them,
// and says whether it answered.
func (s *server) shutOut(w http.ResponseWriter, r *http.Request) bool {
	if s.deps.HeldBoxes == nil {
		return false
	}
	ctx := r.Context()
	t, err := s.deps.Tasks.Load(ctx, taskID(r))
	if err == nil {
		err = s.entersTaskBox(ctx, personOf(ctx), t)
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		s.notFound(w, r)
	case err != nil:
		serverError(w, r, err)
	}
	return err != nil
}
