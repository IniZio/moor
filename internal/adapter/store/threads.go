package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// UnreadInbound lists at most limit deliveries of source stored as they came and not read yet, oldest first.
func (s *Store) UnreadInbound(ctx context.Context, source domain.EventSource, limit int) ([]domain.InboundEvent, error) {
	rows, err := s.db.Query(ctx, `SELECT delivery_id, event, action, received_at, outcome, COALESCE(body::text, ''), tries FROM inbound_events
		WHERE source = $1 AND outcome = '`+domain.UnreadDelivery+`' ORDER BY received_at, delivery_id LIMIT $2`, string(source), limit)
	if err != nil {
		return nil, fmt.Errorf("unread deliveries of %s: %w", source, err)
	}
	defer rows.Close()
	var out []domain.InboundEvent
	for rows.Next() {
		ev, body := domain.InboundEvent{Source: source}, ""
		if err := rows.Scan(&ev.DeliveryID, &ev.Event, &ev.Action, &ev.ReceivedAt, &ev.Outcome, &body, &ev.Tries); err != nil {
			return nil, fmt.Errorf("unread deliveries of %s: %w", source, err)
		}
		ev.ReceivedAt, ev.Body = ev.ReceivedAt.UTC(), []byte(body)
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("unread deliveries of %s: %w", source, err)
	}
	return out, nil
}

// TriedInbound counts one more failed pass of a delivery not read yet and gives the count, 0 when it was read meanwhile.
func (s *Store) TriedInbound(ctx context.Context, source domain.EventSource, delivery string) (int, error) {
	var tries int
	err := s.db.QueryRow(ctx, `UPDATE inbound_events SET tries = tries + 1 WHERE source = $1 AND delivery_id = $2
		AND outcome = '`+domain.UnreadDelivery+`' RETURNING tries`, string(source), delivery).Scan(&tries)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("count a try of delivery %s: %w", delivery, err)
	}
	return tries, nil
}

// Thread reads the thread k names, and false when moor holds none.
func (s *Store) Thread(ctx context.Context, k domain.ThreadKey) (domain.Thread, bool, error) {
	var th domain.Thread
	var task *string
	var line []byte
	err := s.db.QueryRow(ctx, "SELECT task_id, started_by, line FROM threads WHERE surface = $1 AND ref = $2", k.Surface, k.Ref).Scan(&task, &th.StartedBy, &line)
	if errors.Is(err, pgx.ErrNoRows) {
		return th, false, nil
	}
	if err != nil {
		return th, false, fmt.Errorf("thread %s %s: %w", k.Surface, k.Ref, err)
	}
	if task != nil {
		th.Task = domain.TaskID(*task)
	}
	th.Line = &domain.MessageData{}
	if err := json.Unmarshal(line, th.Line); err != nil {
		return th, false, fmt.Errorf("thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return th, true, nil
}

// OpenThread stores a new thread, waiting for its start with th's line, and says whether it was the first of its key.
// Of two at once, the second waits for the first to commit or roll back, so it never holds a second start.
func (s *Store) OpenThread(ctx context.Context, k domain.ThreadKey, th domain.Thread, at time.Time) (bool, error) {
	line, err := json.Marshal(th.Line)
	if err != nil {
		return false, fmt.Errorf("open thread %s %s: %w", k.Surface, k.Ref, err)
	}
	tag, err := s.db.Exec(ctx, `INSERT INTO threads (surface, ref, started_by, line, created_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (surface, ref) DO NOTHING`, k.Surface, k.Ref, string(th.StartedBy), string(line), at.UTC())
	if err != nil {
		return false, fmt.Errorf("open thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return tag.RowsAffected() == 1, nil
}

// StartThread gives a waiting thread its task, clearing the text it waited with, and says whether it was still waiting.
// Of two at once, one does.
func (s *Store) StartThread(ctx context.Context, k domain.ThreadKey, id domain.TaskID) (bool, error) {
	tag, err := s.db.Exec(ctx, "UPDATE threads SET task_id = $3, line = line - 'text' WHERE surface = $1 AND ref = $2 AND task_id IS NULL",
		k.Surface, k.Ref, string(id))
	if err != nil {
		return false, fmt.Errorf("start thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return tag.RowsAffected() == 1, nil
}

// takeThread gives the chat thread of w.TakesThreadOf to the task w creates, as that task's rows are written. A thread
// another task took first, as a second retry pressed at once finds it, refuses the write, so no task is made.
func takeThread(ctx context.Context, tx pgx.Tx, w domain.TaskWrite) error {
	if w.TakesThreadOf == "" {
		return nil
	}
	tag, err := tx.Exec(ctx, "UPDATE threads SET task_id = $1 WHERE task_id = $2", string(w.Task.ID), string(w.TakesThreadOf))
	if err != nil {
		return fmt.Errorf("give the thread of task %s to %s: %w", w.TakesThreadOf, w.Task.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return &domain.StartRefusedError{Reason: domain.ThreadRetried}
	}
	return nil
}

// ClearThreadText clears the text of the line a waiting thread holds, once moor refused its start.
func (s *Store) ClearThreadText(ctx context.Context, k domain.ThreadKey) error {
	if _, err := s.db.Exec(ctx, "UPDATE threads SET line = line - 'text' WHERE surface = $1 AND ref = $2", k.Surface, k.Ref); err != nil {
		return fmt.Errorf("clear the text of thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return nil
}

// SetSurfaceLink keeps why the link to a chat surface is not open, empty once it is. It writes only when the stored
// reason differs, so replicas that say the same leave the row alone and the last to say something else wins. The update
// skips a row that holds the reason already, which writes and locks nothing, and the insert, run only when the update
// matched no row, adds the row once and does nothing after.
func (s *Store) SetSurfaceLink(ctx context.Context, surface, reason string, at time.Time) error {
	tag, err := s.db.Exec(ctx, "UPDATE surface_links SET reason = $2, updated_at = $3 WHERE surface = $1 AND reason IS DISTINCT FROM $2",
		surface, reason, at.UTC())
	if err != nil {
		return fmt.Errorf("keep the %s link's state: %w", surface, err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	_, err = s.db.Exec(ctx, "INSERT INTO surface_links (surface, reason, updated_at) VALUES ($1, $2, $3) ON CONFLICT (surface) DO NOTHING",
		surface, reason, at.UTC())
	if err != nil {
		return fmt.Errorf("keep the %s link's state: %w", surface, err)
	}
	return nil
}

// SetScopeFault keeps that a chat surface's app lacks one of the scopes, a comma separated list as the surface named
// it, with the reason a person reads. Each list is its own fault, written only when its reason differs.
func (s *Store) SetScopeFault(ctx context.Context, surface, scopes, reason string, at time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO surface_faults (surface, scopes, reason, updated_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (surface, scopes) DO UPDATE SET reason = EXCLUDED.reason, updated_at = EXCLUDED.updated_at
		WHERE surface_faults.reason IS DISTINCT FROM EXCLUDED.reason`, surface, scopes, reason, at.UTC())
	if err != nil {
		return fmt.Errorf("keep the %s scope fault %q: %w", surface, scopes, err)
	}
	return nil
}

// ClearHeldScopeFaults drops the faults of a chat surface that name a scope the app was seen to hold: a fault says the
// app lacks every scope of its list, so one held ends it.
func (s *Store) ClearHeldScopeFaults(ctx context.Context, surface string, held []string) error {
	if len(held) == 0 {
		return nil
	}
	_, err := s.db.Exec(ctx, "DELETE FROM surface_faults WHERE surface = $1 AND string_to_array(scopes, ',') && $2::text[]", surface, held)
	if err != nil {
		return fmt.Errorf("clear the %s scope faults: %w", surface, err)
	}
	return nil
}

// SurfaceLink reads why a chat surface is not working, as the link's reason when it is not open and then each scope
// fault's, joined into one text, empty while all is well. Its bool is false when no link state was kept.
func (s *Store) SurfaceLink(ctx context.Context, surface string) (string, bool, error) {
	rows, err := s.db.Query(ctx, `SELECT true, reason FROM surface_links WHERE surface = $1
		UNION ALL SELECT false, reason FROM surface_faults WHERE surface = $1 ORDER BY 1 DESC, 2`, surface)
	if err != nil {
		return "", false, fmt.Errorf("the %s link's state: %w", surface, err)
	}
	defer rows.Close()
	var kept bool
	var reasons []string
	for rows.Next() {
		var link bool
		var reason string
		if err := rows.Scan(&link, &reason); err != nil {
			return "", false, fmt.Errorf("the %s link's state: %w", surface, err)
		}
		kept = kept || link
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}
	if err := rows.Err(); err != nil {
		return "", false, fmt.Errorf("the %s link's state: %w", surface, err)
	}
	return strings.Join(reasons, ". "), kept, nil
}
