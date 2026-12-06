package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// MoveHomeHead records commit as the home's head and gives the head it moved from. moved is false for the first head
// and for the head already recorded, so of the replicas that see one move only one is told.
func (s *Store) MoveHomeHead(ctx context.Context, home domain.Repo, commit domain.Commit) (domain.Commit, bool, error) {
	var from domain.Commit
	moved := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT commit FROM home_heads WHERE repo = $1 FOR UPDATE", home.String()).Scan(&from)
		write := "UPDATE home_heads SET commit = $2, at = now() WHERE repo = $1"
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			write = "INSERT INTO home_heads (repo, commit) VALUES ($1, $2) ON CONFLICT (repo) DO NOTHING"
		case err != nil:
			return fmt.Errorf("read: %w", err)
		case from == commit:
			return nil
		default:
			moved = true
		}
		if _, err := tx.Exec(ctx, write, home.String(), string(commit)); err != nil {
			return fmt.Errorf("write: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", false, fmt.Errorf("move the head of %s: %w", home, err)
	}
	return from, moved, nil
}

// AddHeldOut keeps a held-out run, once per home commit or saved spec version it tries.
func (s *Store) AddHeldOut(ctx context.Context, r domain.HeldOutRun) error {
	ids := make([]int64, len(r.Tries))
	for i, id := range r.Tries {
		ids[i] = int64(id)
	}
	if r.Spec != nil {
		_, err := s.exec(ctx, "add held-out run", `INSERT INTO held_outs (home_to, home_from, tries, task_id, pull, spec_file, spec_from, spec_to)
			VALUES (NULL, '', $1, $2, 0, $3, $4, $5) ON CONFLICT DO NOTHING`, ids, string(r.Task), r.Spec.File, r.Spec.From, r.Spec.To)
		return err
	}
	_, err := s.exec(ctx, "add held-out run", "INSERT INTO held_outs (home_to, home_from, tries, task_id, pull) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (home_to) DO NOTHING",
		string(r.To), string(r.From), ids, string(r.Task), r.Pull)
	return err
}

// PendingHeldOuts are the held-out runs not judged yet, oldest first.
func (s *Store) PendingHeldOuts(ctx context.Context) ([]domain.HeldOutRun, error) {
	return s.heldOuts(ctx, "pending held-out runs", "WHERE verdict = '' ORDER BY at")
}

// HeldOutsOf are the held-out runs of the home changes the task proposed, newest first.
func (s *Store) HeldOutsOf(ctx context.Context, task domain.TaskID) ([]domain.HeldOutRun, error) {
	return s.heldOuts(ctx, "held-out runs of "+string(task), "WHERE task_id = $1 ORDER BY at DESC", string(task))
}

// HeldOutOfTry is the held-out run the Try belongs to, false when no run holds it.
func (s *Store) HeldOutOfTry(ctx context.Context, id domain.TryID) (domain.HeldOutRun, bool, error) {
	runs, err := s.heldOuts(ctx, fmt.Sprintf("held-out run of try %d", id), "WHERE $1 = ANY(tries) LIMIT 1", int64(id))
	if err != nil || len(runs) == 0 {
		return domain.HeldOutRun{}, false, err
	}
	return runs[0], true, nil
}

func (s *Store) heldOuts(ctx context.Context, what, where string, args ...any) ([]domain.HeldOutRun, error) {
	rows, err := s.db.Query(ctx, "SELECT id, COALESCE(home_to, ''), home_from, tries, task_id, pull, verdict, change, at, spec_file, spec_from, spec_to FROM held_outs "+where, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.HeldOutRun, error) {
		var r domain.HeldOutRun
		var ids []int64
		var spec domain.HeldOutSpec
		if err := row.Scan(&r.ID, &r.To, &r.From, &ids, &r.Task, &r.Pull, &r.Verdict, &r.Change, &r.At, &spec.File, &spec.From, &spec.To); err != nil {
			return r, fmt.Errorf("scan: %w", err)
		}
		if spec.File != "" {
			r.Spec = &spec
		}
		for _, id := range ids {
			r.Tries = append(r.Tries, domain.TryID(id))
		}
		return r, nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return out, nil
}

// SetHeldOut gives run id its verdict and change when its verdict is still was, and says whether it did.
func (s *Store) SetHeldOut(ctx context.Context, id int64, was, verdict, change string) (bool, error) {
	tag, err := s.db.Exec(ctx, "UPDATE held_outs SET verdict = $3, change = $4 WHERE id = $1 AND verdict = $2", id, was, verdict, change)
	if err != nil {
		return false, fmt.Errorf("judge held-out run %d: %w", id, err)
	}
	return tag.RowsAffected() == 1, nil
}

// RecentRuns are the newest ended real runs of the spec, at most n, on repositories other than skip: no draft and
// none a Try measured.
func (s *Store) RecentRuns(ctx context.Context, spec string, n int, skip domain.Repo) ([]domain.Task, error) {
	rows, err := s.db.Query(ctx, selectTask+`WHERE spec_name = $1 AND event_source IS NOT NULL AND ended_at IS NOT NULL
		AND draft_of = '' AND event_group NOT LIKE '%+try-%' AND NOT (repo_host = $2 AND repo_path = $3)
		ORDER BY ended_at DESC, id LIMIT $4`, spec, string(skip.Host), string(skip.Path), n)
	if err != nil {
		return nil, fmt.Errorf("recent runs of %s: %w", spec, err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Task, error) { return scanTask(row) })
	if err != nil {
		return nil, fmt.Errorf("recent runs of %s: %w", spec, err)
	}
	return out, nil
}

// ProposedFrom is the task whose proposed change is pull request n of the home, and its repository; an empty id when
// no task proposed it.
func (s *Store) ProposedFrom(ctx context.Context, home domain.Repo, n int) (domain.TaskID, domain.Repo, error) {
	var id domain.TaskID
	var r domain.Repo
	err := s.db.QueryRow(ctx, `SELECT t.id, t.repo_host, t.repo_path FROM asks a JOIN tasks t ON t.id = a.task_id
		WHERE a.change LIKE '%/' || $1 || '/pull/' || $2 ORDER BY a.id DESC LIMIT 1`, string(home.Path), strconv.Itoa(n)).Scan(&id, &r.Host, &r.Path)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", r, nil
	}
	if err != nil {
		return "", r, fmt.Errorf("the task that proposed pull request %d: %w", n, err)
	}
	return id, r, nil
}
