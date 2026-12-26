package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// Page is the page stored with a version of a task's result or the manifest of its files, domain.ErrNotFound when
// there is neither and a *domain.WithdrawnError when a later version withdrew it.
func (s *Store) Page(ctx context.Context, id domain.TaskID, n int) (domain.ResultPage, error) {
	var (
		page   domain.ResultPage
		by     *int
		reason string
	)
	err := s.db.QueryRow(ctx, "SELECT p.page, v.manifest, v.withdrawn_by, v.withdraw_reason, "+
		"CASE WHEN EXISTS (SELECT 1 FROM task_events e WHERE e.task_id = v.task_id AND e.kind = $3 "+
		"AND e.data::jsonb @> jsonb_build_object('version', v.version, 'report', true)) THEN v.summary ELSE '' END "+
		"FROM result_versions v LEFT JOIN result_pages p ON p.task_id = v.task_id AND p.version = v.version WHERE v.task_id = $1 AND v.version = $2",
		string(id), n, string(domain.KindPublished)).Scan(&page.Inline, &page.Manifest, &by, &reason, &page.Report)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return domain.ResultPage{}, fmt.Errorf("task %s page %d: %w", id, n, domain.ErrNotFound)
	case err != nil:
		return domain.ResultPage{}, fmt.Errorf("task %s page %d: %w", id, n, err)
	case by != nil:
		return domain.ResultPage{}, &domain.WithdrawnError{Version: n, By: *by, Reason: reason}
	case page.Inline == nil && page.Manifest == nil:
		return domain.ResultPage{}, fmt.Errorf("task %s page %d: %w", id, n, domain.ErrNotFound)
	}
	return page, nil
}

// HasRow tells whether the task has a row of the kind whose data holds every field of match.
func (s *Store) HasRow(ctx context.Context, id domain.TaskID, kind domain.EventKind, match json.RawMessage) (bool, error) {
	var found bool
	err := s.db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM task_events WHERE task_id = $1 AND kind = $2 AND data::jsonb @> $3::jsonb)", string(id), string(kind), string(match)).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("row of %s: %w", id, err)
	}
	return found, nil
}

// HasNote tells whether the task has a note row with exactly this text.
func (s *Store) HasNote(ctx context.Context, id domain.TaskID, text string) (bool, error) {
	var found bool
	err := s.db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM task_events WHERE task_id = $1 AND kind = 'note' AND data->>'text' = $2)", string(id), text).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("note of %s: %w", id, err)
	}
	return found, nil
}

// HasRunNote tells whether the task's newest run, the rows after its newest reopen note, has a note row with exactly this text.
func (s *Store) HasRunNote(ctx context.Context, id domain.TaskID, text string) (bool, error) {
	var found bool
	err := s.db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM task_events WHERE task_id = $1 AND kind = 'note' AND data->>'text' = $2 AND seq > "+
		"COALESCE((SELECT max(seq) FROM task_events WHERE task_id = $1 AND kind = 'note' AND (data->>'text' = $3 OR starts_with(data->>'text', $4))), 0))",
		string(id), text, domain.PhaseReopened, domain.PhaseReopened+": ").Scan(&found)
	if err != nil {
		return false, fmt.Errorf("note of the run of %s: %w", id, err)
	}
	return found, nil
}
