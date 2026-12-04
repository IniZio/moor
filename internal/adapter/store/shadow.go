package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SaveShadow keeps what a measured task has made on its shadow forge so far, with the bundle of its objects, in place
// of what was kept before. A save that lacks something the kept one has is refused with domain.ErrShadowShrinks.
func (s *Store) SaveShadow(ctx context.Context, id domain.TaskID, sv domain.ShadowSaved) error {
	doc, err := json.Marshal(sv.Made)
	if err != nil {
		return fmt.Errorf("shadow of task %s: %w", id, err)
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("keep the shadow of task %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var kept []byte
	switch err := tx.QueryRow(ctx, "SELECT made FROM shadow_made WHERE task_id = $1 FOR UPDATE", string(id)).Scan(&kept); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("keep the shadow of task %s: %w", id, err)
	default:
		var old domain.ShadowMade
		if err := json.Unmarshal(kept, &old); err != nil {
			return fmt.Errorf("the shadow of task %s: %w", id, err)
		}
		if !sv.Made.Covers(old) {
			return fmt.Errorf("keep the shadow of task %s: %w", id, domain.ErrShadowShrinks)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO shadow_made (task_id, made, bundle) VALUES ($1, $2, $3)
		ON CONFLICT (task_id) DO UPDATE SET made = $2, bundle = $3, saved_at = now()`, string(id), doc, sv.Bundle); err != nil {
		return fmt.Errorf("keep the shadow of task %s: %w", id, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("keep the shadow of task %s: %w", id, err)
	}
	return nil
}

// ShadowMade is what the task made on its shadow forge as last kept, nothing when it kept none.
func (s *Store) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	sv, err := s.shadow(ctx, id, "SELECT made, NULL::bytea FROM shadow_made WHERE task_id = $1")
	return sv.Made, err
}

// ShadowSaved is the task's shadow as last kept, with its bundle, nothing when it kept none.
func (s *Store) ShadowSaved(ctx context.Context, id domain.TaskID) (domain.ShadowSaved, error) {
	return s.shadow(ctx, id, "SELECT made, bundle FROM shadow_made WHERE task_id = $1")
}

// shadow reads the kept row with query, which gives its made state and its bundle or none.
func (s *Store) shadow(ctx context.Context, id domain.TaskID, query string) (domain.ShadowSaved, error) {
	var doc []byte
	var sv domain.ShadowSaved
	err := s.db.QueryRow(ctx, query, string(id)).Scan(&doc, &sv.Bundle)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return sv, nil
	case err != nil:
		return sv, fmt.Errorf("the shadow of task %s: %w", id, err)
	}
	if err := json.Unmarshal(doc, &sv.Made); err != nil {
		return sv, fmt.Errorf("the shadow of task %s: %w", id, err)
	}
	return sv, nil
}
