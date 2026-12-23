package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// copyOfTask is the row of shadow_copies that holds what the task's arm made in the task's own repository, which the
// key spells in lower case.
const copyOfTask = `SELECT c.made FROM tasks t JOIN shadow_copies c ON c.arm_run = t.arm_run AND c.repo_host = lower(t.repo_host)
	AND c.repo_path = lower(t.repo_path) WHERE t.id = $1 AND t.arm_run <> ''`

// ShadowMade is what the task made on its shadow forge as last kept, nothing when it kept none. It is what its arm
// holds in its copy of the task's own repository, and nothing else.
func (s *Store) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	var doc []byte
	switch err := s.db.QueryRow(ctx, copyOfTask, string(id)).Scan(&doc); {
	case errors.Is(err, pgx.ErrNoRows):
		return domain.ShadowMade{}, nil
	case err != nil:
		return domain.ShadowMade{}, fmt.Errorf("the shadow of task %s: %w", id, err)
	}
	var m domain.ShadowMade
	if err := json.Unmarshal(doc, &m); err != nil {
		return domain.ShadowMade{}, fmt.Errorf("the shadow of task %s: %w", id, err)
	}
	return m, nil
}
