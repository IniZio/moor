package task

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// CheckFailed notes on the task that its check could not be made or changed, and why. It notes once: the first
// reason stays, since the next calls fail for the same missing permission. The task and its answer are not touched.
func (s *Service) CheckFailed(ctx context.Context, id domain.TaskID, reason string) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, _ env, t domain.Task) (decision, error) {
		_, noted, err := s.store.NewestNote(ctx, id, domain.PhaseCheckFailed)
		if err != nil || noted {
			return decision{task: t}, wrapIf("look for the check note of "+string(id), err)
		}
		text := domain.NoteText(domain.PhaseCheckFailed, reason)
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}}, nil
	})
}
