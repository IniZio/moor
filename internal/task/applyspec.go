package task

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// ApplySpec saves spec as the next version of the spec the task runs from, its own or the saved one it started from,
// and, in the same write, moves the task to that version and re-resolves the forge grants it holds from grants, its
// permissions.forge. Its permissions.hosts reach the task's Box through the version it moves to. A stale base is refused with domain.ErrStaleSettings, and
// a grant the person who sees with sight could not start a task on is refused with domain.ErrRefused.
func (s *Service) ApplySpec(ctx context.Context, id domain.TaskID, spec domain.TaskSpecWrite, grants []domain.ForgeGrant, sight domain.Sight) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		repos, changes, err := t.AccessChange(grants)
		if err != nil {
			return decision{}, fmt.Errorf("%w: %w", domain.ErrRefused, err)
		}
		if why := domain.GrantRefusal(changes, sight); why != "" {
			return decision{}, fmt.Errorf("%w: %s", domain.ErrRefused, why)
		}
		t.Repos, t.SpecVersion = repos, spec.Base+1
		spec.At = e.now
		text := fmt.Sprintf("%s v%d applied by %s: its permissions reach this run", spec.File, t.SpecVersion, spec.By)
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}, spec: &spec}, nil
	})
}
