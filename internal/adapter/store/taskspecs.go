package store

import (
	"context"
	"errors"
	"fmt"
	"time"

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

// DeleteBoxSpec deletes every version of the own lines of the Box of key. A Box with none is no error.
func (s *Store) DeleteBoxSpec(ctx context.Context, key domain.TaskID) error {
	_, err := s.exec(ctx, "delete the lines of box "+string(key), "DELETE FROM task_specs WHERE file = $1", domain.BoxSpecFile(key))
	return err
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
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON (s.file) s.file, s.version, s.text, s.note, s.saved_by, s.saved_at, p.paused_by, p.paused_at
		FROM task_specs s LEFT JOIN task_spec_pauses p ON p.file = s.file
		WHERE s.file LIKE $1 ORDER BY s.file, s.version DESC`, domain.SavedSpecDir+"%")
	if err != nil {
		return nil, fmt.Errorf("live task specs: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.StoredSpec, error) {
		var o domain.StoredSpec
		var by *string
		var at *time.Time
		if err := row.Scan(&o.File, &o.N, &o.Text, &o.Note, &o.SavedBy, &o.SavedAt, &by, &at); err != nil {
			return o, fmt.Errorf("read a task spec: %w", err)
		}
		o.SavedAt = o.SavedAt.UTC()
		if by != nil && at != nil {
			o.Paused = &domain.SpecPause{By: domain.Person(*by), At: at.UTC()}
		}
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

// PauseTaskSpec pauses the saved task in file. A second pause keeps the first one's person and time.
func (s *Store) PauseTaskSpec(ctx context.Context, file string, p domain.SpecPause) error {
	if _, err := s.db.Exec(ctx, `INSERT INTO task_spec_pauses (file, paused_by, paused_at) VALUES ($1, $2, $3)
		ON CONFLICT (file) DO NOTHING`, file, string(p.By), p.At); err != nil {
		return fmt.Errorf("pause %s: %w", file, err)
	}
	return nil
}

// ResumeTaskSpec takes the pause off the saved task in file, if it has one.
func (s *Store) ResumeTaskSpec(ctx context.Context, file string) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM task_spec_pauses WHERE file = $1", file); err != nil {
		return fmt.Errorf("resume %s: %w", file, err)
	}
	return nil
}

// TaskSpecPause is the pause of the saved task in file, nil when it is not paused.
func (s *Store) TaskSpecPause(ctx context.Context, file string) (*domain.SpecPause, error) {
	var by string
	var at time.Time
	err := s.db.QueryRow(ctx, "SELECT paused_by, paused_at FROM task_spec_pauses WHERE file = $1", file).Scan(&by, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pause of %s: %w", file, err)
	}
	return &domain.SpecPause{By: domain.Person(by), At: at.UTC()}, nil
}
