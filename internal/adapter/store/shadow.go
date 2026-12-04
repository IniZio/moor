package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SaveShadowMade keeps what a measured task has made on its shadow forge so far, in place of what was kept before.
func (s *Store) SaveShadowMade(ctx context.Context, id domain.TaskID, m domain.ShadowMade) error {
	doc, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("shadow of task %s: %w", id, err)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO shadow_made (task_id, made) VALUES ($1, $2)
		ON CONFLICT (task_id) DO UPDATE SET made = $2, saved_at = now()`, string(id), doc); err != nil {
		return fmt.Errorf("keep the shadow of task %s: %w", id, err)
	}
	return nil
}

// ShadowMade is what the task made on its shadow forge as last kept, nothing when it kept none.
func (s *Store) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	var doc []byte
	err := s.db.QueryRow(ctx, "SELECT made FROM shadow_made WHERE task_id = $1", string(id)).Scan(&doc)
	var m domain.ShadowMade
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return m, nil
	case err != nil:
		return m, fmt.Errorf("the shadow of task %s: %w", id, err)
	}
	if err := json.Unmarshal(doc, &m); err != nil {
		return m, fmt.Errorf("the shadow of task %s: %w", id, err)
	}
	return m, nil
}
