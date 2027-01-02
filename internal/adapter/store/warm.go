package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const warmColumns = `repo_host, repo_path, machine_id, input_hash, state, branch, commit, home_commit, image, volume,
	failure, queued_at, built_at, used_at, output, image_bytes, started_at, ended_at, box, dir, task_id`

const selectWarm = "SELECT " + warmColumns + " FROM warm_states "

func scanWarm(row pgx.Row) (domain.WarmRow, error) {
	var w domain.WarmRow
	var built, started, ended *time.Time
	err := row.Scan(&w.Repo.Host, &w.Repo.Path, &w.Machine, &w.Key, &w.Phase, &w.Branch, &w.Commit, &w.HomeCommit, &w.Image, &w.Volume,
		&w.Failure, &w.QueuedAt, &built, &w.UsedAt, &w.Output, &w.ImageBytes, &started, &ended, &w.Box, &w.Dir, &w.Task)
	if err != nil {
		return domain.WarmRow{}, fmt.Errorf("scan warm state: %w", err)
	}
	w.QueuedAt, w.BuiltAt, w.UsedAt, w.StartedAt, w.EndedAt = w.QueuedAt.UTC(), utc(built), w.UsedAt.UTC(), utc(started), utc(ended)
	return w, nil
}

func (s *Store) warmRows(ctx context.Context, where string, args ...any) ([]domain.WarmRow, error) {
	rows, err := s.db.Query(ctx, selectWarm+where, args...)
	if err != nil {
		return nil, fmt.Errorf("warm states: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.WarmRow, error) { return scanWarm(r) })
	if err != nil {
		return nil, fmt.Errorf("warm states: %w", err)
	}
	return out, nil
}

// QueueWarm drops the pair's queued rows of other keys and adds this one in one transaction.
func (s *Store) QueueWarm(ctx context.Context, w domain.WarmRow) (bool, error) {
	added := false
	err := s.InTx(ctx, func(tx *Store) error {
		host, path := string(w.Repo.Host), string(w.Repo.Path)
		tag, err := tx.db.Exec(ctx, `UPDATE warm_states SET box = CASE WHEN box = '' THEN $5 ELSE box END
WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 AND (input_hash = $4 OR ($4 NOT LIKE '%#%' AND input_hash LIKE $4 || '#%'))`,
			host, path, string(w.Machine), w.Key, w.Box)
		if err != nil || tag.RowsAffected() > 0 {
			return wrapped("read", err)
		}
		if _, err := tx.db.Exec(ctx, "DELETE FROM warm_states WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 AND state = 'queued'",
			host, path, string(w.Machine)); err != nil {
			return wrapped("drop the queued", err)
		}
		var used *time.Time
		if !w.UsedAt.IsZero() {
			used = &w.UsedAt
		}
		tag, err = tx.db.Exec(ctx, `INSERT INTO warm_states (repo_host, repo_path, machine_id, input_hash, branch, commit, home_commit, queued_at, used_at, box, dir, state, task_id)
SELECT $1, $2, $3, $4, $5, $6, $7, $8, COALESCE((SELECT max(used_at) FROM warm_states WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3), $9,
	(SELECT max(COALESCE(ended_at, created_at)) FROM tasks WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 AND prepare IS NULL), $8), $10, $11, $12, $13
ON CONFLICT DO NOTHING`, host, path, string(w.Machine), w.Key, w.Branch, string(w.Commit), string(w.HomeCommit), w.QueuedAt, used, w.Box, w.Dir,
			string(cmp.Or(w.Phase, domain.WarmQueued)), string(w.Task))
		added = err == nil && tag.RowsAffected() == 1
		return wrapped("add", err)
	})
	if err != nil {
		return false, fmt.Errorf("queue the warm state %s of %s on %s: %w", w.Key, w.Repo, w.Machine, err)
	}
	return added, nil
}

// ClaimWarm takes a lock on the machine, so of two claims for different repositories there the second sees the first.
func (s *Store) ClaimWarm(ctx context.Context, w domain.WarmRow) (bool, error) {
	claimed := false
	err := s.InTx(ctx, func(tx *Store) error {
		if _, err := tx.db.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "warm claim|"+string(w.Machine)); err != nil {
			return wrapped("lock the host", err)
		}
		tag, err := tx.db.Exec(ctx, `UPDATE warm_states SET state = 'preparing', task_id = $5, queued_at = $6
WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 AND input_hash = $4 AND state = 'queued'
	AND NOT EXISTS (SELECT 1 FROM warm_states WHERE machine_id = $3 AND state IN ('building', 'preparing', 'saving', 'checking'))`,
			string(w.Repo.Host), string(w.Repo.Path), string(w.Machine), w.Key, string(w.Task), w.QueuedAt)
		claimed = err == nil && tag.RowsAffected() == 1
		return wrapped("claim", err)
	})
	if err != nil {
		return false, fmt.Errorf("claim the warm state %s of %s on %s: %w", w.Key, w.Repo, w.Machine, err)
	}
	return claimed, nil
}

func wrapped(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (s *Store) NextWarm(ctx context.Context, machine domain.RunnerID) (domain.WarmRow, bool, error) {
	w, err := scanWarm(s.db.QueryRow(ctx, selectWarm+"WHERE machine_id = $1 AND state = 'building' ORDER BY queued_at LIMIT 1", string(machine)))
	if err == nil {
		return w, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.WarmRow{}, false, err
	}
	w, err = scanWarm(s.db.QueryRow(ctx, `UPDATE warm_states SET state = 'building', started_at = now()
WHERE (repo_host, repo_path, machine_id, input_hash) = (SELECT repo_host, repo_path, machine_id, input_hash FROM warm_states
	WHERE machine_id = $1 AND state = 'queued' ORDER BY queued_at, input_hash LIMIT 1 FOR UPDATE SKIP LOCKED)
	AND NOT EXISTS (SELECT 1 FROM warm_states WHERE machine_id = $1 AND state = 'building')
RETURNING `+warmColumns, string(machine)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.WarmRow{}, false, nil
	}
	if err != nil {
		return domain.WarmRow{}, false, err
	}
	return w, true, nil
}

func (s *Store) EndWarm(ctx context.Context, w domain.WarmRow) error {
	_, err := s.MoveWarm(ctx, domain.WarmBuilding, w)
	return err
}

func (s *Store) MoveWarm(ctx context.Context, from domain.WarmPhase, w domain.WarmRow) (bool, error) {
	var built, ended *time.Time
	if w.Phase != domain.WarmFailed && !w.BuiltAt.IsZero() {
		built = &w.BuiltAt
	}
	if !w.EndedAt.IsZero() {
		ended = &w.EndedAt
	}
	tag, err := s.db.Exec(ctx, `UPDATE warm_states SET state = $5, image = $6, volume = $7, commit = CASE WHEN $8 = '' THEN commit ELSE $8 END,
	built_at = $9, failure = $10, output = $11, image_bytes = $12, ended_at = CASE WHEN $5 IN ('ready', 'failed') THEN COALESCE($13, now()) END
WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 AND input_hash = $4 AND state = $14`,
		string(w.Repo.Host), string(w.Repo.Path), string(w.Machine), w.Key, string(w.Phase), w.Image, w.Volume, string(w.Commit), built, w.Failure,
		w.Output, w.ImageBytes, ended, string(from))
	if err != nil {
		return false, fmt.Errorf("move the warm state %s of %s on %s to %s: %w", w.Key, w.Repo, w.Machine, w.Phase, err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) WarmStates(ctx context.Context, repo domain.Repo, machine domain.RunnerID) ([]domain.WarmRow, error) {
	return s.warmRows(ctx, "WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 ORDER BY queued_at DESC, input_hash",
		string(repo.Host), string(repo.Path), string(machine))
}

func (s *Store) AllWarm(ctx context.Context) ([]domain.WarmRow, error) {
	return s.warmRows(ctx, "ORDER BY repo_host, repo_path, machine_id, queued_at DESC, input_hash")
}

func (s *Store) WarmBuilds(ctx context.Context) ([]domain.WarmRow, error) {
	return s.warmRows(ctx, "WHERE state = 'building' ORDER BY queued_at")
}

func (s *Store) UsedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID, at time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE warm_states SET used_at = $4 WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3",
		string(repo.Host), string(repo.Path), string(machine), at)
	if err != nil {
		return fmt.Errorf("use the warm states of %s on %s: %w", repo, machine, err)
	}
	return nil
}

func (s *Store) DropQueuedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID) error {
	_, err := s.db.Exec(ctx, "DELETE FROM warm_states WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 AND state = 'queued'",
		string(repo.Host), string(repo.Path), string(machine))
	if err != nil {
		return fmt.Errorf("drop the queued warm builds of %s on %s: %w", repo, machine, err)
	}
	return nil
}

func (s *Store) WarmPlaces(ctx context.Context, since time.Time) ([]domain.WarmPlace, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT repo_host, repo_path, machine_id FROM warm_states WHERE used_at >= $1
ORDER BY repo_host, repo_path, machine_id`, since)
	if err != nil {
		return nil, fmt.Errorf("warm places: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.WarmPlace, error) {
		var p domain.WarmPlace
		return p, wrapped("scan", r.Scan(&p.Repo.Host, &p.Repo.Path, &p.Machine))
	})
	if err != nil {
		return nil, fmt.Errorf("warm places: %w", err)
	}
	return out, nil
}

func (s *Store) TaskPlaces(ctx context.Context, since time.Time) ([]domain.WarmPlace, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT repo_host, repo_path, machine_id FROM tasks
WHERE machine_id <> '' AND prepare IS NULL AND COALESCE(ended_at, created_at) >= $1 ORDER BY repo_host, repo_path, machine_id`, since)
	if err != nil {
		return nil, fmt.Errorf("task places: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.WarmPlace, error) {
		var p domain.WarmPlace
		return p, wrapped("scan", r.Scan(&p.Repo.Host, &p.Repo.Path, &p.Machine))
	})
	if err != nil {
		return nil, fmt.Errorf("task places: %w", err)
	}
	return out, nil
}

func (s *Store) MachineWarm(ctx context.Context, machine domain.RunnerID) ([]domain.WarmRow, error) {
	return s.warmRows(ctx, "WHERE machine_id = $1 ORDER BY repo_host, repo_path, queued_at DESC, input_hash", string(machine))
}

func (s *Store) DropWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID, keys []string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM warm_states WHERE repo_host = $1 AND repo_path = $2 AND machine_id = $3 AND input_hash = ANY($4) AND state IN ('queued', 'ready', 'failed')",
		string(repo.Host), string(repo.Path), string(machine), keys)
	if err != nil {
		return fmt.Errorf("drop the warm states of %s on %s: %w", repo, machine, err)
	}
	return nil
}
