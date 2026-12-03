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

// SaveRepoSpec writes the version. Two saves on one base both try to insert the same version number, so the primary
// key lets one win and turns the other into ErrStaleSettings.
func (s *Store) SaveRepoSpec(ctx context.Context, w domain.RepoSpecWrite) (domain.SettingsVersion, error) {
	var saved domain.SettingsVersion
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var newest int
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM repo_specs WHERE repo = $1", w.Repo.Key()).Scan(&newest); err != nil {
			return fmt.Errorf("newest repo spec version: %w", err)
		}
		if newest != w.Base {
			return fmt.Errorf("base %d, newest %d: %w", w.Base, newest, domain.ErrStaleSettings)
		}
		saved = domain.SettingsVersion{N: w.Base + 1, Text: w.Text, Note: w.Note, SavedBy: w.By, SavedAt: w.At.UTC()}
		_, err := tx.Exec(ctx, "INSERT INTO repo_specs (repo, version, text, sha, note, saved_by, saved_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
			w.Repo.Key(), saved.N, saved.Text, domain.RepoSpecSha(saved.Text), saved.Note, saved.SavedBy, saved.SavedAt)
		if err != nil {
			return unique(err, "repo spec version", domain.ErrStaleSettings)
		}
		return nil
	})
	if err != nil {
		return domain.SettingsVersion{}, fmt.Errorf("save repo spec: %w", err)
	}
	return saved, nil
}
