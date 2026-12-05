package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// SpecImport is the one import of the home's task specs, or ErrNotFound before a pass finished it.
func (s *Store) SpecImport(ctx context.Context) (domain.SpecImport, error) {
	var imp domain.SpecImport
	err := s.db.QueryRow(ctx, "SELECT source FROM task_spec_import").Scan(&imp.From)
	if errors.Is(err, pgx.ErrNoRows) {
		return imp, fmt.Errorf("task spec import: %w", domain.ErrNotFound)
	}
	if err != nil {
		return imp, fmt.Errorf("task spec import: %w", err)
	}
	return imp, nil
}

// MarkSpecImport records imp as the import. Of two replicas that finish one, the first recorded stays.
func (s *Store) MarkSpecImport(ctx context.Context, imp domain.SpecImport) error {
	if _, err := s.db.Exec(ctx, "INSERT INTO task_spec_import (source) VALUES ($1) ON CONFLICT (one) DO NOTHING", imp.From); err != nil {
		return fmt.Errorf("record the task spec import: %w", err)
	}
	return nil
}
