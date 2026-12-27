package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/IniZio/moor/internal/domain"
)

// Store keeps tasks in Postgres. Any number of replicas may share one database.
type Store struct {
	pool *pgxpool.Pool
	// db is what the methods read and write through: the pool, or the transaction of an InTx.
	db executor
}

// Open connects to the database named by dsn and applies the pending migrations.
func Open(ctx context.Context, dsn string) (*Store, error) {
	return OpenIn(ctx, dsn, "", DefaultMaxConns)
}

// OpenIn is Open for a schema of the database: it creates the schema when missing, and the tables, the migrations
// and goose's own version table all live in it. The empty schema is the one the database url selects. The pool holds
// at most maxConns connections unless dsn names pool_max_conns.
func OpenIn(ctx context.Context, dsn, schema string, maxConns int32) (*Store, error) {
	if err := CheckSchema(schema); err != nil {
		return nil, fmt.Errorf("database-schema: %w", err)
	}
	cfg, err := poolConfig(dsn, schema, maxConns)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	if schema != "" {
		if err := ensureSchema(ctx, pool, schema); err != nil {
			pool.Close()
			return nil, err
		}
	}
	db := stdlib.OpenDBFromPool(pool)
	err = migrate(ctx, db, schema)
	if closeErr := db.Close(); closeErr != nil && err == nil {
		err = fmt.Errorf("close migration handle: %w", closeErr)
	}
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool, db: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

// Ping reports whether the database answers.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping store: %w", err)
	}
	return nil
}

// querier is what a pool and a transaction share.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// executor is a querier that also writes and can begin a transaction, which on a transaction is a savepoint.
type executor interface {
	querier
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Begin(ctx context.Context) (pgx.Tx, error)
}

// InTx runs fn on a store whose reads and writes all belong to one transaction. The transaction commits when fn
// returns nil and rolls back on any error. The store fn gets must not be used after fn returns, or closed.
func (s *Store) InTx(ctx context.Context, fn func(tx *Store) error) error {
	if err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return fn(&Store{db: tx}) }); err != nil {
		return fmt.Errorf("transaction: %w", err)
	}
	return nil
}

func (s *Store) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	return loadTask(ctx, s.db, id)
}

func loadTask(ctx context.Context, q querier, id domain.TaskID) (domain.Task, error) {
	t, err := scanTask(q.QueryRow(ctx, selectTask+"WHERE id = $1", string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Task{}, fmt.Errorf("task %s: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return t, err
	}
	if t.Lock, err = readLock(ctx, q, id); err != nil || t.Spec == nil {
		return t, err
	}
	t.HomeCommit, err = newestHomeCommit(ctx, q, id)
	return t, err
}

func (s *Store) ByKey(ctx context.Context, key domain.TaskKey) (domain.Task, error) {
	row := s.db.QueryRow(ctx, selectByKey, string(key.Repo.Host), string(key.Repo.Path), string(key.Spec), string(key.Source), string(key.Group), string(key.Rev))
	t, err := scanTask(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Task{}, fmt.Errorf("key %v: %w", key, domain.ErrNotFound)
	}
	return t, err
}

func (s *Store) LiveInGroup(ctx context.Context, repo domain.Repo, spec domain.SpecName, source domain.EventSource, group domain.EventGroup) ([]domain.Task, error) {
	rows, err := s.db.Query(ctx, selectLive, string(repo.Host), string(repo.Path), string(spec), string(source), string(group), liveStates())
	if err != nil {
		return nil, fmt.Errorf("live tasks of %s %s %s %s: %w", repo, spec, source, group, err)
	}
	defer rows.Close()
	var live []domain.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		live = append(live, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("live tasks of %s %s %s %s: %w", repo, spec, source, group, err)
	}
	return live, nil
}

// startedNote matches a "started task" note and captures the id of the task it names.
var startedNote = "^" + regexp.QuoteMeta(domain.NoteText(domain.PhaseTaskStarted, "#")) + "([^ ]+)"

// StartedBy lists the tasks task_start handed the task parent, oldest first: the tasks of the task source whose event
// context names it, and those its "started task" notes name, which a start answered with a task already running.
func (s *Store) StartedBy(ctx context.Context, parent domain.TaskID) ([]domain.Task, error) {
	rows, err := s.db.Query(ctx, selectTask+`WHERE (event_source = $1 AND event_context->>'parent' = $2)
	OR id IN (SELECT substring(data->>'text' FROM $3) FROM task_events WHERE task_id = $2 AND kind = $4 AND data->>'text' ~ $3)
	ORDER BY created_at, id`, string(domain.TaskSource), string(parent), startedNote, string(domain.KindNote))
	if err != nil {
		return nil, fmt.Errorf("tasks started by %s: %w", parent, err)
	}
	defer rows.Close()
	var out []domain.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tasks started by %s: %w", parent, err)
	}
	return out, nil
}

// RunAhead is the oldest live task of the saved task and repository of t made before it, of any source. It reads that
// saved task's tasks on the repository by the event key's prefix and keeps the first before t, in the order of HasNewer.
func (s *Store) RunAhead(ctx context.Context, t domain.Task) (domain.Task, bool, error) {
	if t.Spec == nil {
		return domain.Task{}, false, nil
	}
	t.CreatedAt = t.CreatedAt.Truncate(time.Microsecond)
	rows, err := s.db.Query(ctx, selectLiveOf, string(t.Repo.Host), string(t.Repo.Path), string(t.Spec.Name), liveStates())
	if err != nil {
		return domain.Task{}, false, fmt.Errorf("the run ahead of %s: %w", t.ID, err)
	}
	defer rows.Close()
	for rows.Next() {
		o, err := scanTask(rows)
		if err != nil {
			return domain.Task{}, false, err
		}
		if o.ID != t.ID && o.MadeBefore(t) {
			return o, true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return domain.Task{}, false, fmt.Errorf("the run ahead of %s: %w", t.ID, err)
	}
	return domain.Task{}, false, nil
}

// HasNewer tells whether a task of the same work as t, past waiting, was created after it. The order is the one
// that names the task that replaced a superseded one: creation time, then the id's length and the id. A chat thread's
// task is work of its own, so no other plain prompt is newer than it, nor is it newer than another.
func (s *Store) HasNewer(ctx context.Context, t domain.Task) (bool, error) {
	w := t.Work()
	sql, args := newerEvented, []any{string(w.Repo.Host), string(w.Repo.Path), string(t.ID), string(w.Spec), string(w.Source), string(w.Group)}
	if t.Event == nil || t.Spec == nil {
		sql, args = newerPrompt, []any{string(w.Repo.Host), string(w.Repo.Path), string(t.ID), w.By}
	}
	var newer bool
	if err := s.db.QueryRow(ctx, sql, args...).Scan(&newer); err != nil {
		return false, fmt.Errorf("look for a task newer than %s: %w", t.ID, err)
	}
	return newer, nil
}

const newerAfter = `SELECT EXISTS (SELECT 1 FROM tasks n WHERE n.repo_host = $1 AND n.repo_path = $2 AND n.state <> 'queued'
	AND (n.created_at, length(n.id), n.id) > (SELECT created_at, length(id), id FROM tasks WHERE id = $3)`

const (
	newerEvented = newerAfter + ` AND n.spec_name = $4 AND n.event_source = $5 AND n.event_group = $6)`
	newerPrompt  = newerAfter + ` AND n.event_source IS NULL AND n.started_by = $4
		AND NOT EXISTS (SELECT 1 FROM threads h WHERE h.task_id IN (n.id, $3)))`
)

// Both reads end on the columns of the unique event key, so they walk its index.
const (
	selectKeyed = "WHERE repo_host = $1 AND repo_path = $2 AND spec_name = $3 AND event_source = $4 AND event_group = $5"
)

var (
	selectByKey = selectTask + selectKeyed + " AND event_rev = $6"
	selectLive  = selectTask + selectKeyed + " AND state = ANY($6) ORDER BY created_at, id"
)

var selectLiveOf = selectTask + "WHERE repo_host = $1 AND repo_path = $2 AND spec_name = $3 AND event_source IS NOT NULL AND state = ANY($4) ORDER BY created_at, length(id), id"

func liveStates() []string {
	var names []string
	for s := domain.Queued; s <= domain.Cancelled; s++ {
		if s.Live() {
			names = append(names, s.String())
		}
	}
	return names
}

func (s *Store) Versions(ctx context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	rows, err := s.db.Query(ctx, "SELECT version, output, entry_url, line, summary, digest, published_at, withdrawn_at, COALESCE(withdrawn_by, 0), withdraw_reason, manifest "+
		"FROM result_versions WHERE task_id = $1 ORDER BY version", string(id))
	if err != nil {
		return nil, fmt.Errorf("versions of %s: %w", id, err)
	}
	defer rows.Close()
	var out []domain.ResultVersion
	for rows.Next() {
		v := domain.ResultVersion{Task: id}
		var withdrawnAt *time.Time
		if err := rows.Scan(&v.N, &v.Output, &v.EntryURL, &v.Line, &v.Summary, &v.Digest, &v.PublishedAt, &withdrawnAt, &v.WithdrawnBy, &v.WithdrawReason, &v.Manifest); err != nil {
			return nil, fmt.Errorf("versions of %s: %w", id, err)
		}
		v.PublishedAt = v.PublishedAt.UTC()
		if withdrawnAt != nil {
			v.WithdrawnAt = withdrawnAt.UTC()
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("versions of %s: %w", id, err)
	}
	return out, nil
}

const uniqueViolation = "23505"

// unique turns a unique violation into target and leaves any other error as it is.
func unique(err error, what string, target error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == uniqueViolation {
		return fmt.Errorf("%s: %w", what, target)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func exists(err error, what string) error { return unique(err, what, domain.ErrExists) }
