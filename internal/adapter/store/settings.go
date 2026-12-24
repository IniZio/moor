package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const selectSettings = "SELECT version, text, note, saved_by, saved_at FROM settings_documents "

func scanSettings(row pgx.Row) (domain.SettingsVersion, error) {
	var v domain.SettingsVersion
	if err := row.Scan(&v.N, &v.Text, &v.Note, &v.SavedBy, &v.SavedAt); err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("read settings version: %w", err)
	}
	v.SavedAt = v.SavedAt.UTC()
	return v, nil
}

func (s *Store) LatestSettings(ctx context.Context) (domain.SettingsVersion, error) {
	v, err := scanSettings(s.db.QueryRow(ctx, selectSettings+"ORDER BY version DESC LIMIT 1"))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SettingsVersion{}, fmt.Errorf("settings: %w", domain.ErrNotFound)
	}
	return v, err
}

// SettingsAt is version n of the organisation settings, or ErrNotFound when it has no such version.
func (s *Store) SettingsAt(ctx context.Context, n int) (domain.SettingsVersion, error) {
	v, err := scanSettings(s.db.QueryRow(ctx, selectSettings+"WHERE version = $1", n))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SettingsVersion{}, fmt.Errorf("settings v%d: %w", n, domain.ErrNotFound)
	}
	return v, err
}

func (s *Store) SettingsVersions(ctx context.Context) ([]domain.SettingsVersion, error) {
	rows, err := s.db.Query(ctx, selectSettings+"ORDER BY version DESC")
	if err != nil {
		return nil, fmt.Errorf("settings versions: %w", err)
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
		return nil, fmt.Errorf("settings versions: %w", err)
	}
	return out, nil
}

// SaveSettings writes the version and its secrets in one transaction. Two saves on one base both try to
// insert the same version number, so the primary key lets one win and turns the other into ErrStaleSettings.
func (s *Store) SaveSettings(ctx context.Context, w domain.SettingsWrite) (domain.SettingsVersion, error) {
	var saved domain.SettingsVersion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var newest int
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM settings_documents").Scan(&newest); err != nil {
			return fmt.Errorf("newest settings version: %w", err)
		}
		if newest != w.Base {
			return fmt.Errorf("base %d, newest %d: %w", w.Base, newest, domain.ErrStaleSettings)
		}
		saved = domain.SettingsVersion{N: w.Base + 1, Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At.UTC()}
		_, err := tx.Exec(ctx, "INSERT INTO settings_documents (version, text, note, saved_by, saved_at) VALUES ($1, $2, $3, $4, $5)",
			saved.N, saved.Text, saved.Note, saved.SavedBy, saved.SavedAt)
		if err != nil {
			return unique(err, "settings version", domain.ErrStaleSettings)
		}
		return keepSecrets(ctx, tx, w)
	})
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save settings: %w", err)
	}
	return saved, nil
}

// keepSecrets stores the secrets a seed document carried. A save never drops one.
func keepSecrets(ctx context.Context, tx pgx.Tx, w domain.SettingsWrite) error {
	for _, sec := range w.Secrets {
		if err := setSecret(ctx, tx, "", sec, w.By); err != nil {
			return err
		}
	}
	return nil
}

// setSecret stores the value of a secret of repo, empty for the org's, and moves the secret generation on.
func setSecret(ctx context.Context, tx pgx.Tx, repo string, sec domain.SealedSecret, by domain.Person) error {
	_, err := tx.Exec(ctx, `INSERT INTO secret_values (repo, connection, ciphertext, key_id, updated_at, set_by) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (repo, connection) DO UPDATE SET ciphertext = $3, key_id = $4, updated_at = $5, set_by = $6`,
		repo, sec.Key, sec.Ciphertext, sec.KeyID, sec.UpdatedAt.UTC(), by)
	if err != nil {
		return fmt.Errorf("store secret of %q: %w", sec.Key, err)
	}
	return nextGeneration(ctx, tx)
}

// deleteSecret drops the value of a secret of repo, ErrNotFound when none is stored, and moves the generation on.
func deleteSecret(ctx context.Context, tx pgx.Tx, repo, key string) error {
	tag, err := tx.Exec(ctx, "DELETE FROM secret_values WHERE repo = $1 AND connection = $2", repo, key)
	if err != nil {
		return fmt.Errorf("delete secret of %q: %w", key, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("secret of %q: %w", key, domain.ErrNotFound)
	}
	return nextGeneration(ctx, tx)
}

func nextGeneration(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "UPDATE secret_generation SET n = n + 1"); err != nil {
		return fmt.Errorf("move the secret generation on: %w", err)
	}
	return nil
}

// SetOrgSecret stores the value of the org secret sec.Key as by's.
func (s *Store) SetOrgSecret(ctx context.Context, sec domain.SealedSecret, by domain.Person) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return setSecret(ctx, tx, "", sec, by) }); err != nil {
		return fmt.Errorf("set org secret: %w", err)
	}
	return nil
}

// DeleteOrgSecret drops the value of the org secret key, ErrNotFound when none is stored.
func (s *Store) DeleteOrgSecret(ctx context.Context, key string) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return deleteSecret(ctx, tx, "", key) }); err != nil {
		return fmt.Errorf("delete org secret: %w", err)
	}
	return nil
}

// SecretGeneration counts the writes of every secret, org or repository.
func (s *Store) SecretGeneration(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRow(ctx, "SELECT n FROM secret_generation").Scan(&n); err != nil {
		return 0, fmt.Errorf("secret generation: %w", err)
	}
	return n, nil
}

func (s *Store) Secret(ctx context.Context, key string) (domain.SealedSecret, error) {
	sec := domain.SealedSecret{Key: key}
	err := s.db.QueryRow(ctx, "SELECT ciphertext, key_id, updated_at FROM secret_values WHERE repo = '' AND connection = $1", key).
		Scan(&sec.Ciphertext, &sec.KeyID, &sec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SealedSecret{}, fmt.Errorf("secret of %q: %w", key, domain.ErrNotFound)
	}
	if err != nil {
		return domain.SealedSecret{}, fmt.Errorf("secret of %q: %w", key, err)
	}
	sec.UpdatedAt = sec.UpdatedAt.UTC()
	return sec, nil
}

const selectSecretChips = "SELECT connection, set_by, updated_at FROM secret_values WHERE repo = $1 ORDER BY connection"

func scanSecretChip(row pgx.CollectableRow) (domain.SecretChip, error) {
	var c domain.SecretChip
	if err := row.Scan(&c.Name, &c.SetBy, &c.SetAt); err != nil {
		return c, fmt.Errorf("read a secret: %w", err)
	}
	c.SetAt = c.SetAt.UTC()
	return c, nil
}

// OrgSecrets are the org secrets that have a stored value, by key, with who stored each and when.
func (s *Store) OrgSecrets(ctx context.Context) ([]domain.SecretChip, error) {
	rows, err := s.db.Query(ctx, selectSecretChips, "")
	if err != nil {
		return nil, fmt.Errorf("org secrets: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanSecretChip)
	if err != nil {
		return nil, fmt.Errorf("org secrets: %w", err)
	}
	return out, nil
}
