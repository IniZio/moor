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

// copyOfTask is the row of shadow_copies that holds what the task's arm made in the task's own repository, which the
// key spells in lower case.
const copyOfTask = `FROM tasks t JOIN shadow_copies c ON c.arm_run = t.arm_run AND c.repo_host = lower(t.repo_host)
	AND c.repo_path = lower(t.repo_path) WHERE t.id = $1 AND t.arm_run <> ''`

// ShadowMade is what the task made on its shadow forge as last kept, nothing when it kept none. It is the row its arm
// holds for the task's own repository, or else the task's own row of the older table.
func (s *Store) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	sv, err := s.shadow(ctx, id, "SELECT c.made, NULL::bytea "+copyOfTask, "SELECT made, NULL::bytea FROM shadow_made WHERE task_id = $1")
	return sv.Made, err
}

// ShadowSaved is the task's shadow as last kept, with its bundle, nothing when it kept none. It reads the same row
// ShadowMade does.
func (s *Store) ShadowSaved(ctx context.Context, id domain.TaskID) (domain.ShadowSaved, error) {
	return s.shadow(ctx, id, "SELECT c.made, c.bundle "+copyOfTask, "SELECT made, bundle FROM shadow_made WHERE task_id = $1")
}

// shadow reads the kept row with the first of queries that finds one. Each gives its made state and its bundle or none.
func (s *Store) shadow(ctx context.Context, id domain.TaskID, queries ...string) (domain.ShadowSaved, error) {
	var sv domain.ShadowSaved
	for _, query := range queries {
		var doc []byte
		err := s.db.QueryRow(ctx, query, string(id)).Scan(&doc, &sv.Bundle)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			continue
		case err != nil:
			return sv, fmt.Errorf("the shadow of task %s: %w", id, err)
		}
		if err := json.Unmarshal(doc, &sv.Made); err != nil {
			return sv, fmt.Errorf("the shadow of task %s: %w", id, err)
		}
		return sv, nil
	}
	return sv, nil
}
