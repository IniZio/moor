package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

type skippedSpec struct {
	File    string `json:"file"`
	Problem string `json:"problem"`
}

// SpecImport is the one import of the home's task specs, or ErrNotFound before a pass finished it.
func (s *Store) SpecImport(ctx context.Context) (domain.SpecImport, error) {
	var (
		imp     domain.SpecImport
		skipped []byte
	)
	err := s.db.QueryRow(ctx, "SELECT source, skipped FROM task_spec_import").Scan(&imp.From, &skipped)
	if errors.Is(err, pgx.ErrNoRows) {
		return imp, fmt.Errorf("task spec import: %w", domain.ErrNotFound)
	}
	if err != nil {
		return imp, fmt.Errorf("task spec import: %w", err)
	}
	var files []skippedSpec
	if err := json.Unmarshal(skipped, &files); err != nil {
		return imp, fmt.Errorf("task spec import: the skipped files: %w", err)
	}
	for _, f := range files {
		imp.Skipped = append(imp.Skipped, domain.SpecFile{File: f.File, Problem: f.Problem})
	}
	return imp, nil
}

// MarkSpecImport records imp as the import. Of two replicas that finish one, the first recorded stays.
func (s *Store) MarkSpecImport(ctx context.Context, imp domain.SpecImport) error {
	files := make([]skippedSpec, len(imp.Skipped))
	for i, f := range imp.Skipped {
		files[i] = skippedSpec{File: f.File, Problem: f.Problem}
	}
	skipped, err := json.Marshal(files)
	if err != nil {
		return fmt.Errorf("record the task spec import: %w", err)
	}
	if _, err := s.db.Exec(ctx, "INSERT INTO task_spec_import (source, skipped) VALUES ($1, $2) ON CONFLICT (one) DO NOTHING", imp.From, skipped); err != nil {
		return fmt.Errorf("record the task spec import: %w", err)
	}
	return nil
}
