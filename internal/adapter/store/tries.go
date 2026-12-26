package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// KeepUsage keeps the newest usage the runner read for the task, and fills its lock's model when the lock has none.
func (s *Store) KeepUsage(ctx context.Context, id domain.TaskID, u domain.Usage) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO task_usage (task_id, steps, tokens, model) VALUES ($1, $2, $3, $4)
			ON CONFLICT (task_id) DO UPDATE SET steps = $2, tokens = $3, model = $4, at = now()`, string(id), u.Steps, u.Tokens, u.Model); err != nil {
			return fmt.Errorf("write: %w", err)
		}
		return fillLock(ctx, tx, id, domain.Started{Model: u.Model})
	})
	if err != nil {
		return fmt.Errorf("keep task %s usage: %w", id, err)
	}
	return nil
}

// Usages is the kept usage of each task that has one.
func (s *Store) Usages(ctx context.Context, ids []domain.TaskID) (map[domain.TaskID]domain.Usage, error) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = string(id)
	}
	rows, err := s.db.Query(ctx, "SELECT task_id, steps, tokens, model FROM task_usage WHERE task_id = ANY($1)", keys)
	if err != nil {
		return nil, fmt.Errorf("task usage: %w", err)
	}
	out := map[domain.TaskID]domain.Usage{}
	var id string
	var u domain.Usage
	_, err = pgx.ForEachRow(rows, []any{&id, &u.Steps, &u.Tokens, &u.Model}, func() error {
		out[domain.TaskID(id)] = u
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("task usage: %w", err)
	}
	return out, nil
}

// ExperimentTasks are the newest tasks whose lock records an arm of the named experiment, at most limit, each with
// its arm and, as its case, its spec's name or "prompt".
func (s *Store) ExperimentTasks(ctx context.Context, name string, limit int) ([]domain.TryTask, error) {
	rows, err := s.db.Query(ctx, `SELECT l.task_id, l.lock->'experiments'->>$1, COALESCE(t.spec_name, 'prompt')
		FROM task_locks l JOIN tasks t ON t.id = l.task_id WHERE l.lock->'experiments' ? $1
		ORDER BY t.created_at DESC, t.id LIMIT $2`, name, limit)
	if err != nil {
		return nil, fmt.Errorf("experiment %s tasks: %w", name, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.TryTask, error) {
		var tt domain.TryTask
		return tt, r.Scan(&tt.Task, &tt.Arm, &tt.Case)
	})
	if err != nil {
		return nil, fmt.Errorf("experiment %s tasks: %w", name, err)
	}
	return out, nil
}

// AddTry keeps a started Try and its tasks, and gives its number.
func (s *Store) AddTry(ctx context.Context, t domain.HomeTry) (domain.TryID, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		c := changeColumns(t.Change)
		if err := tx.QueryRow(ctx, `INSERT INTO tries (spec, home_ref, base_ref, spec_text, spec_version, base_version, runs, created_by, retry_key, sent_digest)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), NULLIF($10, '')) RETURNING id`,
			t.Spec, c.homeRef, c.baseRef, c.specText, c.specVersion, c.baseVersion, t.N, string(t.By), t.Key, t.Sent).Scan(&id); err != nil {
			return fmt.Errorf("write: %w", err)
		}
		for i, tt := range t.Tasks {
			if _, err := tx.Exec(ctx, "INSERT INTO try_tasks (try_id, seq, task_id, arm, case_input) VALUES ($1, $2, $3, $4, $5)",
				id, i, string(tt.Task), string(tt.Arm), tt.Case); err != nil {
				return fmt.Errorf("task %s: %w", tt.Task, err)
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("add try: %w", err)
	}
	return domain.TryID(id), nil
}

// TryByKey is the Try the person started with the key, with its tasks, or ErrNotFound.
func (s *Store) TryByKey(ctx context.Context, by domain.Person, key string) (domain.HomeTry, error) {
	var id int64
	err := s.db.QueryRow(ctx, "SELECT id FROM tries WHERE created_by = $1 AND retry_key = $2", string(by), key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.HomeTry{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.HomeTry{}, fmt.Errorf("try of key: %w", err)
	}
	return s.LoadTry(ctx, domain.TryID(id))
}

// LoadTry is the Try and its tasks in start order, or ErrNotFound.
func (s *Store) LoadTry(ctx context.Context, id domain.TryID) (domain.HomeTry, error) {
	t := domain.HomeTry{ID: id}
	var c tryColumns
	var key, sent *string
	err := s.db.QueryRow(ctx, `SELECT spec, home_ref, base_ref, spec_text, spec_version, base_version, runs, created_by, created_at, retry_key, sent_digest
		FROM tries WHERE id = $1`, int64(id)).
		Scan(&t.Spec, &c.homeRef, &c.baseRef, &c.specText, &c.specVersion, &c.baseVersion, &t.N, &t.By, &t.Created, &key, &sent)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, domain.ErrNotFound
	}
	if err != nil {
		return t, fmt.Errorf("try %d: %w", id, err)
	}
	t.Created, t.Change, t.Key, t.Sent = t.Created.UTC(), c.change(), deref(key), deref(sent)
	rows, err := s.db.Query(ctx, "SELECT task_id, arm, case_input FROM try_tasks WHERE try_id = $1 ORDER BY seq", int64(id))
	if err != nil {
		return t, fmt.Errorf("try %d tasks: %w", id, err)
	}
	var tt domain.TryTask
	_, err = pgx.ForEachRow(rows, []any{&tt.Task, &tt.Arm, &tt.Case}, func() error {
		t.Tasks = append(t.Tasks, tt)
		if !slices.Contains(t.Cases, tt.Case) {
			t.Cases = append(t.Cases, tt.Case)
		}
		return nil
	})
	if err != nil {
		return t, fmt.Errorf("try %d tasks: %w", id, err)
	}
	return t, nil
}

// TryChangeOf is the change of the Try that started the task, or ErrNotFound when no Try did.
func (s *Store) TryChangeOf(ctx context.Context, task domain.TaskID) (domain.TryChange, error) {
	var c tryColumns
	err := s.db.QueryRow(ctx, `SELECT t.home_ref, t.base_ref, t.spec_text, t.spec_version, t.base_version
		FROM tries t JOIN try_tasks tt ON tt.try_id = t.id WHERE tt.task_id = $1`, string(task)).
		Scan(&c.homeRef, &c.baseRef, &c.specText, &c.specVersion, &c.baseVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("the try of task %s: %w", task, err)
	}
	return c.change(), nil
}

// tryColumns are a Try's change as its row keeps it: a Try of the home fills the refs, a Try of the saved task the
// versions and its draft, and a Try of both fills both.
type tryColumns struct {
	homeRef, specText        *string
	baseRef                  string
	specVersion, baseVersion *int
}

func changeColumns(c domain.TryChange) tryColumns {
	var out tryColumns
	if h, ok := c.HomeChange(); ok {
		out.homeRef, out.baseRef = &h.Ref, h.BaseRef
	}
	if s, ok := c.SavedChange(); ok {
		out.baseVersion = &s.Base
		if s.Text != "" {
			out.specText = &s.Text
		} else {
			out.specVersion = &s.Version
		}
	}
	return out
}

func (c tryColumns) change() domain.TryChange {
	home := domain.HomeRefs{Ref: deref(c.homeRef), BaseRef: c.baseRef}
	if c.baseVersion == nil {
		return home
	}
	out := domain.SpecVersions{Text: deref(c.specText), Base: *c.baseVersion, AtHome: home}
	if c.specVersion != nil {
		out.Version = *c.specVersion
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
