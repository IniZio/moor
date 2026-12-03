package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const selectRepoSpecs = "SELECT version, text, note, saved_by, saved_at FROM repo_specs WHERE repo = $1 "

// LatestRepoSpec is the newest version of the repository's spec, or ErrNotFound when it has none.
func (s *Store) LatestRepoSpec(ctx context.Context, repo domain.Repo) (domain.SettingsVersion, error) {
	v, err := scanSettings(s.db.QueryRow(ctx, selectRepoSpecs+"ORDER BY version DESC LIMIT 1", repo.Key()))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SettingsVersion{}, fmt.Errorf("repo spec of %s: %w", repo.Key(), domain.ErrNotFound)
	}
	return v, err
}

// RepoSpecRepos lists the repositories that have a spec, as host/owner/name in lower case, sorted.
func (s *Store) RepoSpecRepos(ctx context.Context) ([]domain.Repo, error) {
	rows, err := s.db.Query(ctx, "SELECT DISTINCT repo FROM repo_specs ORDER BY repo")
	if err != nil {
		return nil, fmt.Errorf("repositories with a spec: %w", err)
	}
	defer rows.Close()
	var out []domain.Repo
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("repositories with a spec: %w", err)
		}
		if host, path, ok := strings.Cut(key, "/"); ok {
			out = append(out, domain.Repo{Host: domain.RepoHost(host), Path: domain.RepoPath(path)})
		}
	}
	return out, rows.Err() //nolint:wrapcheck // the rows name the query
}

// RepoSpecAt is version n of the repository's spec, or ErrNotFound when it has no such version.
func (s *Store) RepoSpecAt(ctx context.Context, repo domain.Repo, n int) (domain.SettingsVersion, error) {
	v, err := scanSettings(s.db.QueryRow(ctx, selectRepoSpecs+"AND version = $2", repo.Key(), n))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SettingsVersion{}, fmt.Errorf("repo spec v%d of %s: %w", n, repo.Key(), domain.ErrNotFound)
	}
	return v, err
}

// RepoSpecVersions lists every version of the repository's spec, newest first.
func (s *Store) RepoSpecVersions(ctx context.Context, repo domain.Repo) ([]domain.SettingsVersion, error) {
	rows, err := s.db.Query(ctx, selectRepoSpecs+"ORDER BY version DESC", repo.Key())
	if err != nil {
		return nil, fmt.Errorf("repo spec versions of %s: %w", repo.Key(), err)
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
		return nil, fmt.Errorf("repo spec versions of %s: %w", repo.Key(), err)
	}
	return out, nil
}

// SaveRepoSpec writes the version and drops the stored value of each secret it no longer names. Two saves on one base
// both try to insert the same version number, so the primary key lets one win and turns the other into
// ErrStaleSettings.
func (s *Store) SaveRepoSpec(ctx context.Context, w domain.RepoSpecWrite) (domain.SettingsVersion, error) {
	var saved domain.SettingsVersion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		if saved, err = insertRepoSpec(ctx, tx, w.Repo, w.Base, domain.SettingsVersion{Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At}); err != nil {
			return err
		}
		keep := w.Keep
		if keep == nil {
			keep = []string{}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM secret_values WHERE repo = $1 AND NOT (connection = ANY($2))", w.Repo.Key(), keep); err != nil {
			return fmt.Errorf("drop secrets of removed blocks: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save repo spec: %w", err)
	}
	return saved, nil
}

// WriteRepoSecret stores or removes one secret value of the repository and saves its spec text again as a version
// with the write's note, in one transaction.
func (s *Store) WriteRepoSecret(ctx context.Context, w domain.RepoSecretWrite) (domain.SettingsVersion, error) {
	var saved domain.SettingsVersion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		if saved, err = insertRepoSpec(ctx, tx, w.Repo, w.Base, domain.SettingsVersion{Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At}); err != nil {
			return err
		}
		if w.Sealed == nil {
			_, err = tx.Exec(ctx, "DELETE FROM secret_values WHERE repo = $1 AND connection = $2", w.Repo.Key(), w.Name)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO secret_values (repo, connection, ciphertext, key_id, updated_at) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (repo, connection) DO UPDATE SET ciphertext = $3, key_id = $4, updated_at = $5`,
				w.Repo.Key(), w.Name, w.Sealed.Ciphertext, w.Sealed.KeyID, w.Sealed.UpdatedAt.UTC())
		}
		if err != nil {
			return fmt.Errorf("write secret %q of %s: %w", w.Name, w.Repo.Key(), err)
		}
		return nil
	})
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("write repo secret: %w", err)
	}
	return saved, nil
}

// insertRepoSpec adds v as version base+1 of the repository's spec, refusing any base but the newest.
func insertRepoSpec(ctx context.Context, tx pgx.Tx, repo domain.Repo, base int, v domain.SettingsVersion) (domain.SettingsVersion, error) {
	var newest int
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM repo_specs WHERE repo = $1", repo.Key()).Scan(&newest); err != nil {
		return v, fmt.Errorf("newest repo spec version: %w", err)
	}
	if newest != base {
		return v, fmt.Errorf("base %d, newest %d: %w", base, newest, domain.ErrStaleSettings)
	}
	v.N, v.SavedAt = base+1, v.SavedAt.UTC()
	_, err := tx.Exec(ctx, "INSERT INTO repo_specs (repo, version, text, sha, note, saved_by, saved_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
		repo.Key(), v.N, v.Text, domain.RepoSpecSha(v.Text), v.Note, v.SavedBy, v.SavedAt)
	if err != nil {
		return v, unique(err, "repo spec version", domain.ErrStaleSettings)
	}
	return v, nil
}

// RepoSecret is the stored value of the repository's secret name, or ErrNotFound.
func (s *Store) RepoSecret(ctx context.Context, repo domain.Repo, name string) (domain.SealedSecret, error) {
	sec := domain.SealedSecret{Key: name}
	err := s.db.QueryRow(ctx, "SELECT ciphertext, key_id, updated_at FROM secret_values WHERE repo = $1 AND connection = $2", repo.Key(), name).
		Scan(&sec.Ciphertext, &sec.KeyID, &sec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SealedSecret{}, fmt.Errorf("secret %q of %s: %w", name, repo.Key(), domain.ErrNotFound)
	}
	if err != nil {
		return domain.SealedSecret{}, fmt.Errorf("secret %q of %s: %w", name, repo.Key(), err)
	}
	sec.UpdatedAt = sec.UpdatedAt.UTC()
	return sec, nil
}

// RepoSecrets are the repository's secrets that have a stored value, by name, and when each was stored.
func (s *Store) RepoSecrets(ctx context.Context, repo domain.Repo) ([]domain.RepoSecretChip, error) {
	rows, err := s.db.Query(ctx, "SELECT connection, updated_at FROM secret_values WHERE repo = $1 ORDER BY connection", repo.Key())
	if err != nil {
		return nil, fmt.Errorf("secrets of %s: %w", repo.Key(), err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.RepoSecretChip, error) {
		var c domain.RepoSecretChip
		if err := row.Scan(&c.Name, &c.StoredAt); err != nil {
			return c, fmt.Errorf("read a secret: %w", err)
		}
		c.StoredAt = c.StoredAt.UTC()
		return c, nil
	})
	if err != nil {
		return nil, fmt.Errorf("secrets of %s: %w", repo.Key(), err)
	}
	return out, nil
}
