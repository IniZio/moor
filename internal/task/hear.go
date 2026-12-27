package task

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// Hear takes d, a line written outside moor, by the road the portal takes for a line typed there, domain.LineRoad: it
// reopens an ended task whose containers are gone, holds the line for the start of one not started, and steers any
// other, held until typed. Refused as Reopen and Steer refuse.
func (s *Service) Hear(ctx context.Context, id domain.TaskID, d domain.MessageData) (Outcome, error) {
	t, err := s.store.Load(ctx, id)
	if err != nil {
		return Outcome{}, fmt.Errorf("load %s: %w", id, err)
	}
	newer, err := s.newerRun(ctx, t)
	if err != nil {
		return Outcome{}, err
	}
	switch t.LineRoad(s.clock.Now(), newer) {
	case domain.LineReopens:
		d.Held = domain.HeldStart
		return s.Reopen(ctx, id, d)
	case domain.LineHeld:
		d.Held = domain.HeldStart
		return s.RecordMessage(ctx, id, d)
	case domain.LineTyped, domain.LineRefused:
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
