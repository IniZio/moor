package task

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// Hear takes d, a line written outside moor, as a portal message: it reopens an ended task whose containers are gone,
// waits for the start of one not started, and steers any other, held until typed. Refused as Reopen and Steer refuse.
func (s *Service) Hear(ctx context.Context, id domain.TaskID, d domain.MessageData) (Outcome, error) {
	t, err := s.store.Load(ctx, id)
	if err != nil {
		return Outcome{}, fmt.Errorf("load %s: %w", id, err)
	}
	if t.Ended() {
		d.Held = domain.HeldStart
		if out, err := s.Reopen(ctx, id, d); !errors.Is(err, domain.ErrRefused) {
			return out, err
		}
	}
	if t.State == domain.Queued || t.State == domain.Starting {
		d.Held = domain.HeldStart
		return s.RecordMessage(ctx, id, d)
	}
	steered, err := s.Steer(ctx, id)
	if err != nil {
		return steered, err
	}
	d.Held = domain.HeldScreen
	out, err := s.RecordMessage(ctx, id, d)
	out.Effects = append(steered.Effects, out.Effects...)
	return out, err
}
