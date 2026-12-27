package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const selectRepoSpecs = "SELECT version, text, note, saved_by, saved_at FROM repo_specs WHERE repo = $1 "

// noSettings is the refusal of a read of settings when there is no settings repository: ErrNotFound, as for a
// repository with none stored.
func noSettings(what string) error {
	return fmt.Errorf("%s of no repository: %w", what, domain.ErrNotFound)
}

// LatestRepoSpec is the newest version of the settings repository's spec, or ErrNotFound when it has none.
func (s *Store) LatestRepoSpec(ctx context.Context, settings domain.SettingsRepo) (domain.SettingsVersion, error) {
	repo, ok := settings.Repo()
	if !ok {
		return domain.SettingsVersion{}, noSettings("repo spec")
	}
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

// RepoSpecAt is version n of the settings repository's spec, or ErrNotFound when it has no such version.
func (s *Store) RepoSpecAt(ctx context.Context, settings domain.SettingsRepo, n int) (domain.SettingsVersion, error) {
	repo, ok := settings.Repo()
	if !ok {
		return domain.SettingsVersion{}, noSettings("repo spec")
	}
	v, err := scanSettings(s.db.QueryRow(ctx, selectRepoSpecs+"AND version = $2", repo.Key(), n))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SettingsVersion{}, fmt.Errorf("repo spec v%d of %s: %w", n, repo.Key(), domain.ErrNotFound)
	}
	return v, err
}

// RepoSpecVersions lists every version of the settings repository's spec, newest first, none with no settings repository.
func (s *Store) RepoSpecVersions(ctx context.Context, settings domain.SettingsRepo) ([]domain.SettingsVersion, error) {
	repo, ok := settings.Repo()
	if !ok {
		return nil, nil
	}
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

// SaveRepoSpec writes the version. Two saves on one base both try to insert the same version number, so the primary
// key lets one win and turns the other into ErrStaleSettings. A save never drops a stored secret.
func (s *Store) SaveRepoSpec(ctx context.Context, w domain.RepoSpecWrite) (domain.SettingsVersion, error) {
	var saved domain.SettingsVersion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		saved, err = insertVersion(ctx, tx, repoSpecs, w.Repo.Key(), w.Base, domain.SettingsVersion{Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At})
		return err
	})
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save repo spec: %w", err)
	}
	return saved, nil
}

// DeleteRepoSpec drops every version of the repository's spec and every secret value it has, and says whether it had a
// spec. Its tasks are not touched.
func (s *Store) DeleteRepoSpec(ctx context.Context, repo domain.Repo) (bool, error) {
	var had bool
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM repo_specs WHERE repo = $1", repo.Key())
		if err != nil {
			return err //nolint:wrapcheck // wrapped below
		}
		had = tag.RowsAffected() > 0
		_, err = tx.Exec(ctx, "DELETE FROM secret_values WHERE repo = $1", repo.Key())
		return err //nolint:wrapcheck // wrapped below
	})
	if err != nil {
		return false, fmt.Errorf("delete repo spec of %s: %w", repo.Key(), err)
	}
	return had, nil
}

// SetRepoSecret stores the value of the repository's secret sec.Key as by's.
func (s *Store) SetRepoSecret(ctx context.Context, repo domain.Repo, sec domain.SealedSecret, by domain.Person) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return setSecret(ctx, tx, repo.Key(), sec, by) }); err != nil {
		return fmt.Errorf("set secret of %s: %w", repo.Key(), err)
	}
	return nil
}

// DeleteRepoSecret drops the value of the repository's secret name, ErrNotFound when none is stored.
func (s *Store) DeleteRepoSecret(ctx context.Context, repo domain.Repo, name string) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return deleteSecret(ctx, tx, repo.Key(), name) }); err != nil {
		return fmt.Errorf("delete secret of %s: %w", repo.Key(), err)
	}
	return nil
}

// RepoSecret is the stored value of the settings repository's secret name, or ErrNotFound.
func (s *Store) RepoSecret(ctx context.Context, settings domain.SettingsRepo, name string) (domain.SealedSecret, error) {
	repo, ok := settings.Repo()
	if !ok {
		return domain.SealedSecret{}, noSettings("secret " + strconv.Quote(name))
	}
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

// RepoSecrets are the settings repository's secrets that have a stored value, by name, with who stored each and when:
// none with no settings repository.
func (s *Store) RepoSecrets(ctx context.Context, settings domain.SettingsRepo) ([]domain.SecretChip, error) {
	repo, ok := settings.Repo()
	if !ok {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, selectSecretChips, repo.Key())
	if err != nil {
		return nil, fmt.Errorf("secrets of %s: %w", repo.Key(), err)
	}
	out, err := pgx.CollectRows(rows, scanSecretChip)
	if err != nil {
		return nil, fmt.Errorf("secrets of %s: %w", repo.Key(), err)
	}
	return out, nil
}
