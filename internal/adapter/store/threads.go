package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// ClearThreadText clears the text of the line a waiting thread holds, once moor refused its start.
func (s *Store) ClearThreadText(ctx context.Context, k domain.ThreadKey) error {
	if _, err := s.db.Exec(ctx, "UPDATE threads SET line = line - 'text' WHERE surface = $1 AND ref = $2", k.Surface, k.Ref); err != nil {
		return fmt.Errorf("clear the text of thread %s %s: %w", k.Surface, k.Ref, err)
	}
	return nil
}

// SetSurfaceLink keeps why the link to a chat surface is not open, empty once it is.
func (s *Store) SetSurfaceLink(ctx context.Context, surface, reason string, at time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO surface_links (surface, reason, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (surface) DO UPDATE SET reason = EXCLUDED.reason, updated_at = EXCLUDED.updated_at`, surface, reason, at.UTC())
	if err != nil {
		return fmt.Errorf("keep the %s link's state: %w", surface, err)
	}
	return nil
}

// SurfaceLink reads why the link to a chat surface is not open, empty while it is, and false when none was kept.
func (s *Store) SurfaceLink(ctx context.Context, surface string) (string, bool, error) {
	var reason string
	err := s.db.QueryRow(ctx, "SELECT reason FROM surface_links WHERE surface = $1", surface).Scan(&reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("the %s link's state: %w", surface, err)
	}
	return reason, true, nil
}
