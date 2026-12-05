package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const selectTaskSpecs = "SELECT version, text, note, saved_by, saved_at FROM task_specs WHERE file = $1 "

// LatestTaskSpec is the newest version of the task spec in file, or ErrNotFound when it has none.
func (s *Store) LatestTaskSpec(ctx context.Context, file string) (domain.SettingsVersion, error) {
	v, err := scanSettings(s.db.QueryRow(ctx, selectTaskSpecs+"ORDER BY version DESC LIMIT 1", file))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SettingsVersion{}, fmt.Errorf("task spec %s: %w", file, domain.ErrNotFound)
	}
	return v, err
}

// TaskSpecAt is version n of the task spec in file, or ErrNotFound when it has none.
func (s *Store) TaskSpecAt(ctx context.Context, file string, n int) (domain.SettingsVersion, error) {
	v, err := scanSettings(s.db.QueryRow(ctx, selectTaskSpecs+"AND version = $2", file, n))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SettingsVersion{}, fmt.Errorf("task spec %s v%d: %w", file, n, domain.ErrNotFound)
	}
	return v, err
}

// TaskSpecVersions lists every version of the task spec in file, newest first.
func (s *Store) TaskSpecVersions(ctx context.Context, file string) ([]domain.SettingsVersion, error) {
	rows, err := s.db.Query(ctx, selectTaskSpecs+"ORDER BY version DESC", file)
	if err != nil {
		return nil, fmt.Errorf("task spec versions of %s: %w", file, err)
	}
	defer rows.Close()
	var out []domain.SettingsVersion
	for rows.Next() {
		v, err := scanSettings(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("task spec versions of %s: %w", file, err)
	}
	return out, nil
}

// LiveTaskSpecs lists the newest version of each saved spec, the files under tasks/, by file. A task's own spec is
// not listed.
func (s *Store) LiveTaskSpecs(ctx context.Context) ([]domain.StoredSpec, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON (file) file, version, text, note, saved_by, saved_at
		FROM task_specs WHERE file LIKE $1 ORDER BY file, version DESC`, domain.SavedSpecDir+"%")
	if err != nil {
		return nil, fmt.Errorf("live task specs: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.StoredSpec, error) {
		var o domain.StoredSpec
		if err := row.Scan(&o.File, &o.N, &o.Text, &o.Note, &o.SavedBy, &o.SavedAt); err != nil {
			return o, fmt.Errorf("read a task spec: %w", err)
		}
		o.SavedAt = o.SavedAt.UTC()
		return o, nil
	})
	if err != nil {
		return nil, fmt.Errorf("live task specs: %w", err)
	}
	return out, nil
}

// SaveTaskSpec writes the version. Two saves on one base both try to insert the same version number, so the primary
// key lets one win and turns the other into ErrStaleSettings.
func (s *Store) SaveTaskSpec(ctx context.Context, w domain.TaskSpecWrite) (domain.SettingsVersion, error) {
	var saved domain.SettingsVersion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		saved, err = insertVersion(ctx, tx, taskSpecs, w.File, w.Base, domain.SettingsVersion{Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At})
		return err
	})
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save task spec: %w", err)
	}
	return saved, nil
}
