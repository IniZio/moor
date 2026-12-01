package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const selectMirrors = `SELECT machine_id, repo_host, repo_path, branch, tip, size_bytes, packs, filled_at, refreshed_at, used_at,
	first_fill_seconds, failure FROM git_mirrors `

func scanMirror(row pgx.CollectableRow) (domain.MirrorRow, error) {
	var m domain.MirrorRow
	var filled, refreshed, used *time.Time
	err := row.Scan(&m.Machine, &m.Repo.Host, &m.Repo.Path, &m.Branch, &m.Tip, &m.SizeBytes, &m.Packs, &filled, &refreshed, &used,
		&m.FirstFillSeconds, &m.Failure)
	if err != nil {
		return domain.MirrorRow{}, fmt.Errorf("scan git mirror: %w", err)
	}
	m.FilledAt, m.RefreshedAt, m.UsedAt = utc(filled), utc(refreshed), utc(used)
	return m, nil
}

func (s *Store) mirrorRows(ctx context.Context, where string, args ...any) ([]domain.MirrorRow, error) {
	rows, err := s.db.Query(ctx, selectMirrors+where, args...)
	if err != nil {
		return nil, fmt.Errorf("git mirrors: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanMirror)
	if err != nil {
		return nil, fmt.Errorf("git mirrors: %w", err)
	}
	return out, nil
}

func (s *Store) GitMirrors(ctx context.Context, machine domain.RunnerID) ([]domain.MirrorRow, error) {
	return s.mirrorRows(ctx, "WHERE machine_id = $1 ORDER BY repo_host, repo_path", string(machine))
}

func (s *Store) AllGitMirrors(ctx context.Context) ([]domain.MirrorRow, error) {
	return s.mirrorRows(ctx, "ORDER BY repo_host, repo_path, machine_id")
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// SaveGitMirrors replaces the machine's rows in one transaction, keeping each repository's later use.
func (s *Store) SaveGitMirrors(ctx context.Context, machine domain.RunnerID, rows []domain.MirrorRow) error {
	err := s.InTx(ctx, func(tx *Store) error {
		hosts, paths := make([]string, len(rows)), make([]string, len(rows))
		for i, r := range rows {
			hosts[i], paths[i] = strings.ToLower(string(r.Repo.Host)), strings.ToLower(string(r.Repo.Path))
		}
		if _, err := tx.db.Exec(ctx, `DELETE FROM git_mirrors WHERE machine_id = $1
AND (repo_host, repo_path) NOT IN (SELECT * FROM unnest($2::text[], $3::text[]))`, string(machine), hosts, paths); err != nil {
			return wrapped("drop the unlisted", err)
		}
		for i, r := range rows {
			_, err := tx.db.Exec(ctx, `INSERT INTO git_mirrors (machine_id, repo_host, repo_path, branch, tip, size_bytes, packs, filled_at,
	refreshed_at, used_at, first_fill_seconds, failure)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (machine_id, repo_host, repo_path) DO UPDATE SET branch = $4, tip = $5, size_bytes = $6, packs = $7, filled_at = $8,
	refreshed_at = $9, used_at = GREATEST(git_mirrors.used_at, $10), first_fill_seconds = $11, failure = $12`,
				string(machine), hosts[i], paths[i], r.Branch, string(r.Tip), r.SizeBytes, r.Packs, nullTime(r.FilledAt),
				nullTime(r.RefreshedAt), nullTime(r.UsedAt), r.FirstFillSeconds, r.Failure)
			if err != nil {
				return wrapped("save "+domain.MirrorKey(r.Repo), err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("save the git mirrors of %s: %w", machine, err)
	}
	return nil
}

func (s *Store) DropGitMirrors(ctx context.Context, machine domain.RunnerID, repos []domain.Repo) error {
	hosts, paths := make([]string, len(repos)), make([]string, len(repos))
	for i, r := range repos {
		hosts[i], paths[i] = strings.ToLower(string(r.Host)), strings.ToLower(string(r.Path))
	}
	_, err := s.db.Exec(ctx, `DELETE FROM git_mirrors WHERE machine_id = $1
AND (repo_host, repo_path) IN (SELECT * FROM unnest($2::text[], $3::text[]))`, string(machine), hosts, paths)
	if err != nil {
		return fmt.Errorf("drop the git mirrors of %s: %w", machine, err)
	}
	return nil
}
