package task

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// ApplyOwnSpec saves spec as the next version of the task's own spec and, in the same write, re-resolves the forge
// grants the task holds from grants, its permissions.forge. A stale base is refused with domain.ErrStaleSettings.
func (s *Service) ApplyOwnSpec(ctx context.Context, id domain.TaskID, spec domain.TaskSpecWrite, grants []domain.ForgeGrant) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		repos, err := domain.ResolveGrants(grants, t.Repo)
		if err != nil {
			return decision{}, fmt.Errorf("%w: %w", domain.ErrRefused, err)
		}
		t.Repos, t.SpecVersion = repos, spec.Base+1
		spec.At = e.now
		text := fmt.Sprintf("%s v%d applied by %s: its forge permissions reach this run", spec.File, t.SpecVersion, spec.By)
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}, spec: &spec}, nil
	})
}
