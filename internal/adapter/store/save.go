package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/IniZio/moor/internal/domain"
)

// Save applies w in one transaction. The task row stays locked from the version check to the
// commit, so two writers of one task take turns and the second finds a newer version.
func (s *Store) Save(ctx context.Context, w domain.TaskWrite) (domain.Task, error) {
	var saved domain.Task
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		saved, err = save(ctx, tx, w)
		return err
	})
	if err != nil {
		return domain.Task{}, fmt.Errorf("save task %s: %w", w.Task.ID, err)
	}
	return saved, nil
}

func save(ctx context.Context, tx pgx.Tx, w domain.TaskWrite) (domain.Task, error) {
	var lastSeq int64
	if !w.Create {
		var err error
		if lastSeq, err = lockRow(ctx, tx, w.Task); err != nil {
			return domain.Task{}, err
		}
	}
	if err := checkEvents(w, lastSeq); err != nil {
		return domain.Task{}, err
	}
	if err := writeTask(ctx, tx, w); err != nil {
		return domain.Task{}, err
	}
	if err := writeEvents(ctx, tx, w.Events); err != nil {
		return domain.Task{}, err
	}
	if err := writeOwnSpec(ctx, tx, w.Spec); err != nil {
		return domain.Task{}, err
	}
	if err := writeHomeCommit(ctx, tx, w); err != nil {
		return domain.Task{}, err
	}
	if err := writeVersion(ctx, tx, w); err != nil {
		return domain.Task{}, err
	}
	return loadTask(ctx, tx, w.Task.ID)
}

// writeOwnSpec stores the task's own spec as version Base+1, which a version stored on that base before refuses.
func writeOwnSpec(ctx context.Context, tx pgx.Tx, s *domain.TaskSpecWrite) error {
	if s == nil {
		return nil
	}
	_, err := insertVersion(ctx, tx, taskSpecs, s.File, s.Base, domain.SettingsVersion{Text: s.Text, Note: s.Note, SavedBy: s.By, SavedAt: s.At})
	if err != nil {
		return fmt.Errorf("task spec %s: %w", s.File, err)
	}
	return nil
}

// lockRow locks the stored row and refuses a writer that loaded an older version.
func lockRow(ctx context.Context, tx pgx.Tx, t domain.Task) (int64, error) {
	var version, lastSeq int64
	err := tx.QueryRow(ctx, "SELECT version, last_seq FROM tasks WHERE id = $1 FOR UPDATE", string(t.ID)).Scan(&version, &lastSeq)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, fmt.Errorf("task %s: %w", t.ID, domain.ErrNotFound)
	case err != nil:
		return 0, fmt.Errorf("lock task %s: %w", t.ID, err)
	case version != t.Version:
		return 0, fmt.Errorf("task %s at version %d, write has %d: %w", t.ID, version, t.Version, domain.ErrStaleVersion)
	}
	return lastSeq, nil
}

// checkEvents wants the rows to continue the stored seq with no gap and the task's last_seq to
// name the last of them. The version check has made the writer's view the stored one.
func checkEvents(w domain.TaskWrite, lastSeq int64) error {
	seq := lastSeq
	for _, ev := range w.Events {
		seq++
		if ev.Seq != seq || ev.Task != w.Task.ID {
			return fmt.Errorf("task %s event seq %d, want %d", w.Task.ID, ev.Seq, seq)
		}
	}
	if w.Task.LastSeq != seq {
		return fmt.Errorf("task %s last_seq %d, events end at %d", w.Task.ID, w.Task.LastSeq, seq)
	}
	return nil
}

func writeTask(ctx context.Context, tx pgx.Tx, w domain.TaskWrite) error {
	args, err := taskArgs(w.Task, w.Task.Version+1)
	if err != nil {
		return err
	}
	sql := updateTask
	if w.Create {
		sql = insertTask
	}
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		return taskTaken(err, w.Task)
	}
	return nil
}

// threadIndex is the index that holds one task per thread.
const threadIndex = "tasks_one_per_thread"

// taskTaken reads a failed write of t: domain.ErrThreadTaken when another task holds its thread, domain.ErrExists for
// any other unique row it repeats.
func taskTaken(err error, t domain.Task) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == uniqueViolation && pg.ConstraintName == threadIndex {
		return fmt.Errorf("task %s on %s: %w", t.ID, t.Thread, domain.ErrThreadTaken)
	}
	return exists(err, fmt.Sprintf("task %s", t.ID))
}

func writeEvents(ctx context.Context, tx pgx.Tx, rows []domain.EventRow) error {
	if len(rows) == 0 {
		return nil
	}
	var batch pgx.Batch
	for _, r := range rows {
		batch.Queue("INSERT INTO task_events (task_id, seq, at, kind, data) VALUES ($1, $2, $3, $4, $5)",
			string(r.Task), r.Seq, r.At, string(r.Kind), nilIfEmpty(r.Data))
	}
	results := tx.SendBatch(ctx, &batch)
	for _, r := range rows {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("task %s event %d: %w", r.Task, r.Seq, err)
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("task events: %w", err)
	}
	return nil
}

// writeVersion stores the new result version, if any, the versions of the tables it includes, and the withdrawals it
// makes.
func writeVersion(ctx context.Context, tx pgx.Tx, w domain.TaskWrite) error {
	if w.Result == nil {
		return nil
	}
	if err := writeResult(ctx, tx, w.Task.ID, *w.Result, w.Page); err != nil {
		return err
	}
	for _, v := range w.Included {
		if err := writeResult(ctx, tx, w.Task.ID, v, nil); err != nil {
			return err
		}
	}
	return withdraw(ctx, tx, w)
}

// withdraw marks the earlier versions ws names, unless already withdrawn, and deletes the pages of every withdrawn
// version of the task, in the transaction of the version that withdraws them.
func withdraw(ctx context.Context, tx pgx.Tx, tw domain.TaskWrite) error {
	if len(tw.Withdraw) == 0 {
		return nil
	}
	id, by := tw.Task.ID, *tw.Result
	for _, w := range tw.Withdraw {
		_, err := tx.Exec(ctx, "UPDATE result_versions SET withdrawn_at = $3, withdrawn_by = $4, withdraw_reason = $5 "+
			"WHERE task_id = $1 AND version = $2 AND version < $4 AND withdrawn_by IS NULL", string(id), w.Version, by.PublishedAt, by.N, w.Reason)
		if err != nil {
			return fmt.Errorf("task %s withdraw %d: %w", id, w.Version, err)
		}
	}
	_, err := tx.Exec(ctx, "DELETE FROM result_pages p USING result_versions v "+
		"WHERE p.task_id = $1 AND v.task_id = p.task_id AND v.version = p.version AND v.withdrawn_by IS NOT NULL", string(id))
	if err != nil {
		return fmt.Errorf("task %s withdrawn pages: %w", id, err)
	}
	return nil
}

// writeResult wants the next version number. A digest the task has published is refused, so
// publishing the same page twice stores it once.
func writeResult(ctx context.Context, tx pgx.Tx, id domain.TaskID, r domain.ResultVersion, page []byte) error {
	var latest int
	if err := tx.QueryRow(ctx, "SELECT COALESCE(max(version), 0) FROM result_versions WHERE task_id = $1", string(id)).Scan(&latest); err != nil {
		return fmt.Errorf("task %s versions: %w", id, err)
	}
	what := fmt.Sprintf("task %s result %d", id, r.N)
	if r.N != latest+1 {
		return fmt.Errorf("%s: %w", what, domain.ErrExists)
	}
	_, err := tx.Exec(ctx, "INSERT INTO result_versions (task_id, version, entry_url, line, summary, digest, published_at, manifest, output) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)",
		string(id), r.N, r.EntryURL, r.Line, r.Summary, r.Digest, r.PublishedAt, r.Manifest, cmp.Or(r.Output, domain.ResultOutput))
	if err != nil {
		return exists(err, what)
	}
	if len(page) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, "INSERT INTO result_pages (task_id, version, page) VALUES ($1, $2, $3)", string(id), r.N, page); err != nil {
		return fmt.Errorf("%s page: %w", what, err)
	}
	return nil
}
