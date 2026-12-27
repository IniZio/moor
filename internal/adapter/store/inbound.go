package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// RecordInbound stores a delivery and says whether it was the first of its id. A delivery already stored is left
// as it is.
func (s *Store) RecordInbound(ctx context.Context, ev domain.InboundEvent) (bool, error) {
	var body any
	if ev.Body != nil {
		body = string(ev.Body)
	}
	tag, err := s.db.Exec(ctx, `INSERT INTO inbound_events (source, delivery_id, event, action, received_at, outcome, body)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (source, delivery_id) DO NOTHING`,
		string(ev.Source), ev.DeliveryID, ev.Event, ev.Action, ev.ReceivedAt.UTC(), ev.Outcome, body)
	if err != nil {
		return false, fmt.Errorf("record delivery %s: %w", ev.DeliveryID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReclaimInbound takes a stored delivery whose outcome is still outcome as received again; of two at once, one does.
func (s *Store) ReclaimInbound(ctx context.Context, source domain.EventSource, delivery, outcome string) (bool, error) {
	tag, err := s.db.Exec(ctx, "UPDATE inbound_events SET outcome = 'received' WHERE source = $1 AND delivery_id = $2 AND outcome = $3",
		string(source), delivery, outcome)
	if err != nil {
		return false, fmt.Errorf("reclaim delivery %s: %w", delivery, err)
	}
	return tag.RowsAffected() == 1, nil
}

// WaitingDelivery is the stored delivery whose outcome ends in mark, and that outcome: a mention that waits for its
// writer to connect an account or set a key, which mark names by its comment. False when none does.
func (s *Store) WaitingDelivery(ctx context.Context, source domain.EventSource, mark string) (string, string, bool, error) {
	var delivery, outcome string
	err := s.db.QueryRow(ctx, "SELECT delivery_id, outcome FROM inbound_events WHERE source = $1 AND right(outcome, length($2)) = $2 ORDER BY received_at LIMIT 1",
		string(source), mark).Scan(&delivery, &outcome)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", "", false, nil
	case err != nil:
		return "", "", false, fmt.Errorf("the delivery waiting %s: %w", mark, err)
	}
	return delivery, outcome, true, nil
}

// LinkInbound says that a delivery started a task.
func (s *Store) LinkInbound(ctx context.Context, source domain.EventSource, delivery string, id domain.TaskID) error {
	_, err := s.db.Exec(ctx, "INSERT INTO inbound_event_tasks (source, delivery_id, task_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING",
		string(source), delivery, string(id))
	if err != nil {
		return fmt.Errorf("link delivery %s to task %s: %w", delivery, id, err)
	}
	return nil
}

// FinishInbound sets what the portal did with a delivery and clears the body it was kept with, in one statement.
func (s *Store) FinishInbound(ctx context.Context, source domain.EventSource, delivery, outcome string) error {
	if _, err := s.db.Exec(ctx, "UPDATE inbound_events SET outcome = $3, body = NULL WHERE source = $1 AND delivery_id = $2", string(source), delivery, outcome); err != nil {
		return fmt.Errorf("finish delivery %s: %w", delivery, err)
	}
	return nil
}

// Inbound reads a stored delivery and the tasks it started, in the order they were made. A delivery never stored
// is domain.ErrNotFound.
func (s *Store) Inbound(ctx context.Context, source domain.EventSource, delivery string) (domain.InboundEvent, []domain.TaskID, error) {
	ev := domain.InboundEvent{Source: source, DeliveryID: delivery}
	err := s.db.QueryRow(ctx, "SELECT event, action, received_at, outcome FROM inbound_events WHERE source = $1 AND delivery_id = $2",
		string(source), delivery).Scan(&ev.Event, &ev.Action, &ev.ReceivedAt, &ev.Outcome)
	if err != nil {
		return ev, nil, notFound(err, fmt.Sprintf("delivery %s", delivery))
	}
	ev.ReceivedAt = ev.ReceivedAt.UTC()
	rows, err := s.db.Query(ctx, `SELECT t.task_id FROM inbound_event_tasks t JOIN tasks k ON k.id = t.task_id
		WHERE t.source = $1 AND t.delivery_id = $2 ORDER BY k.created_at, k.id`, string(source), delivery)
	if err != nil {
		return ev, nil, fmt.Errorf("tasks of delivery %s: %w", delivery, err)
	}
	defer rows.Close()
	var ids []domain.TaskID
	for rows.Next() {
		var id domain.TaskID
		if err := rows.Scan(&id); err != nil {
			return ev, nil, fmt.Errorf("tasks of delivery %s: %w", delivery, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return ev, nil, fmt.Errorf("tasks of delivery %s: %w", delivery, err)
	}
	return ev, ids, nil
}
