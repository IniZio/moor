package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

type reachRow struct {
	Repo string `json:"repo"`
	Push bool   `json:"push"`
}

// Reach reads the person's repositories as last read, and a zero Reach before any read.
func (s *Store) Reach(ctx context.Context, a domain.ForgeAccount) (domain.Reach, error) {
	return readReach(ctx, s.db, a)
}

func readReach(ctx context.Context, q querier, a domain.ForgeAccount) (domain.Reach, error) {
	var r domain.Reach
	var raw []byte
	var failed *time.Time
	err := q.QueryRow(ctx, "SELECT repositories, fetched_at, failed_at, outdated FROM person_repositories WHERE forge_host = $1 AND forge_user_id = $2",
		a.Host, a.ID).Scan(&raw, &r.FetchedAt, &failed, &r.Outdated)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("read the repositories of %s: %w", a.Login, err)
	}
	var rows []reachRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return r, fmt.Errorf("read the repositories of %s: %w", a.Login, err)
	}
	for _, row := range rows {
		repo, err := domain.ParseRepo(row.Repo)
		if err != nil {
			return r, fmt.Errorf("read the repositories of %s: %w", a.Login, err)
		}
		r.Repos = append(r.Repos, domain.RepoAccess{Repo: repo, Push: row.Push})
	}
	if failed != nil {
		r.FailedAt = *failed
	}
	return r, nil
}

// RefreshReach runs fn on the set and pair with the person locked, so one racing replica reads the forge.
func (s *Store) RefreshReach(ctx context.Context, a domain.ForgeAccount, fn func(domain.Reach, domain.SealedTokens) (domain.Reach, error)) (domain.Reach, error) {
	var next domain.Reach
	err := s.InTx(ctx, func(tx *Store) error {
		pair, err := tx.lockedPair(ctx, a)
		if err != nil {
			return err
		}
		cur, err := readReach(ctx, tx.db, a)
		if err != nil {
			return err
		}
		if next, err = fn(cur, pair); err != nil {
			return err
		}
		return tx.saveReach(ctx, a, next)
	})
	return next, err
}

func (s *Store) saveReach(ctx context.Context, a domain.ForgeAccount, r domain.Reach) error {
	rows := make([]reachRow, len(r.Repos))
	for i, ra := range r.Repos {
		rows[i] = reachRow{Repo: ra.Repo.String(), Push: ra.Push}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("save the repositories of %s: %w", a.Login, err)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO person_repositories (forge_host, forge_user_id, repositories, fetched_at, failed_at, outdated)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (forge_host, forge_user_id) DO UPDATE SET repositories = EXCLUDED.repositories, fetched_at = EXCLUDED.fetched_at,
			failed_at = EXCLUDED.failed_at, outdated = EXCLUDED.outdated`,
		a.Host, a.ID, raw, r.FetchedAt, endsOrNull(r.FailedAt), r.Outdated); err != nil {
		return fmt.Errorf("save the repositories of %s: %w", a.Login, err)
	}
	return nil
}

// OutdateReaches has every person's set read again on their next request, as an installation changed.
func (s *Store) OutdateReaches(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, "UPDATE person_repositories SET outdated = true"); err != nil {
		return fmt.Errorf("outdate the repositories of people: %w", err)
	}
	return nil
}

// sightKeys is host/path of each repository the sight sees, NULL for all.
func sightKeys(s domain.Sight) []string {
	repos, all := s.Within()
	if all {
		return nil
	}
	keys := make([]string, 0, len(repos))
	for _, r := range repos {
		keys = append(keys, r.String())
	}
	return keys
}
