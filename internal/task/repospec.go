package task

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// RepoSpecUsed notes the version of its repository's spec, "v<N> <sum>", that the task's Box policy merged, when it is
// not the one the task's notes hold already. A repository with no spec, used empty, notes nothing.
func (s *Service) RepoSpecUsed(ctx context.Context, events Events, id domain.TaskID, used string) (Outcome, error) {
	r, found, err := events.NewestNote(ctx, id, domain.PhaseRepoSpec)
	if err != nil {
		return Outcome{}, fmt.Errorf("repo spec of %s: %w", id, err)
	}
	var n domain.NoteData
	if used == "" || (found && json.Unmarshal(r.Data, &n) == nil && n.Text == domain.NoteText(domain.PhaseRepoSpec, used)) {
		return Outcome{}, nil
	}
	return s.simple(ctx, id, func(_ env, t domain.Task) (decision, error) {
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseRepoSpec, used)}}}}, nil
	})
}
