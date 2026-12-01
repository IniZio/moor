package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

const defaultListLimit = 200

var replacedBy = `CASE WHEN state = 'superseded' THEN (
	SELECT n.id FROM tasks n
	WHERE n.repo_host = t.repo_host AND n.repo_path = t.repo_path AND n.spec_name = t.spec_name
		AND n.event_source = t.event_source AND n.event_group = t.event_group AND n.created_at > t.created_at
	ORDER BY n.created_at, length(n.id), n.id LIMIT 1) END`

// outputKindSQL is the kind of output a task_events row e makes, and NULL for a row that makes none. It reads rows as
// domain.OutputsOf does: a delivered answer with a link is a comment.
const outputKindSQL = `(CASE WHEN e.kind = 'output' AND e.data->>'url' <> '' THEN e.data->>'kind'
	WHEN e.kind = 'delivered' AND e.data->>'url' <> '' THEN 'comment' END)`

// The filters are optional parameters: a NULL one narrows nothing, so one statement serves every combination.
var listSQL = "SELECT " + strings.Join(taskColumns, ", ") + ", " + replacedBy + ` AS replaced_by FROM tasks t
WHERE ($1::text IS NULL OR spec_name = $1)
	AND (NOT $2::boolean OR spec_name IS NULL)
	AND ($3::text IS NULL OR (repo_host = $3 AND repo_path = $4::text))
	AND ($5::text IS NULL OR started_by = $5)
	AND (NOT $6::boolean OR starts_with(started_by, $7::text))
	AND ($8::text[] IS NULL OR state = ANY($8))
	AND ($10::text[] IS NULL OR repo_host || '/' || repo_path = ANY($10))
	AND ($11::text IS NULL OR EXISTS (SELECT 1 FROM task_events e WHERE e.task_id = t.id AND ` + outputKindSQL + ` = $11))
	AND (NOT $12::boolean OR NOT EXISTS (SELECT 1 FROM task_events e WHERE e.task_id = t.id AND ` + outputKindSQL + ` IS NOT NULL))
ORDER BY created_at DESC, length(id) DESC, id DESC
LIMIT $9`

const startersSQL = `SELECT started_by FROM tasks
WHERE ($1::text IS NULL OR spec_name = $1)
	AND (NOT $2::boolean OR spec_name IS NULL)
	AND started_by <> '' AND NOT starts_with(started_by, $3::text)
	AND ($4::text[] IS NULL OR repo_host || '/' || repo_path = ANY($4))
GROUP BY started_by
ORDER BY lower(started_by), started_by`

const taskReposSQL = `SELECT repo_host, repo_path FROM tasks
WHERE ($1::text IS NULL OR spec_name = $1)
	AND (NOT $2::boolean OR spec_name IS NULL)
	AND ($3::text[] IS NULL OR repo_host || '/' || repo_path = ANY($3))
GROUP BY repo_host, repo_path
ORDER BY lower(repo_path), repo_host`

func textOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// listArgs lists the parameters of listSQL for f, with NULL for each filter that is left empty.
func listArgs(f domain.TaskFilter, limit int) []any {
	var host, path *string
	if f.Repo.Complete() {
		h, p := string(f.Repo.Host), string(f.Repo.Path)
		host, path = &h, &p
	}
	var states []string
	if f.Group != "" {
		states = []string{}
		for _, st := range f.Group.States() {
			states = append(states, st.String())
		}
	}
	return []any{textOrNil(string(f.Spec)), f.FromPrompt, host, path, textOrNil(string(f.StartedBy)), f.ByEvent, domain.EventStarterPrefix, states, limit + 1, sightKeys(f.Sight), textOrNil(string(f.Produced)), f.ProducedNone}
}

// ListTasks lists the tasks that match f, newest first.
func (s *Store) ListTasks(ctx context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	rows, err := s.db.Query(ctx, listSQL, listArgs(f, limit)...)
	if err != nil {
		return domain.TaskList{}, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()
	var out domain.TaskList
	for rows.Next() {
		var replaced *string
		t, err := scanTaskWith(rows, &replaced)
		if err != nil {
			return domain.TaskList{}, err
		}
		it := domain.TaskListing{Task: t}
		if replaced != nil {
			it.ReplacedBy = domain.TaskID(*replaced)
		}
		out.Items = append(out.Items, it)
	}
	if err := rows.Err(); err != nil {
		return domain.TaskList{}, fmt.Errorf("list tasks: %w", err)
	}
	if len(out.Items) > limit {
		out.Items, out.More = out.Items[:limit], true
	}
	return out, s.addOutputs(ctx, out.Items)
}

// A published row is read for its version only, since its summary can be long.
const outputRowsSQL = `SELECT task_id, seq, at, kind,
	CASE WHEN kind = 'published' THEN json_build_object('version', data->'version') ELSE data END
FROM task_events
WHERE task_id = ANY($1) AND kind IN ('output', 'delivered', 'published') ORDER BY task_id, seq`

func (s *Store) addOutputs(ctx context.Context, items []domain.TaskListing) error {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = string(it.Task.ID)
	}
	rows, err := s.db.Query(ctx, outputRowsSQL, ids)
	if err != nil {
		return fmt.Errorf("outputs of the listed tasks: %w", err)
	}
	byTask, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.EventRow, error) {
		var r domain.EventRow
		err := row.Scan(&r.Task, &r.Seq, &r.At, &r.Kind, &r.Data)
		r.At = r.At.UTC()
		return r, err //nolint:wrapcheck // wrapped below with the query's name
	})
	if err != nil {
		return fmt.Errorf("outputs of the listed tasks: %w", err)
	}
	grouped := map[domain.TaskID][]domain.EventRow{}
	for _, r := range byTask {
		grouped[r.Task] = append(grouped[r.Task], r)
	}
	for i := range items {
		items[i].Outputs = domain.OutputsOf(grouped[items[i].Task.ID])
		items[i].Page = domain.NewestPage(grouped[items[i].Task.ID])
	}
	return nil
}

// Starters lists the people who started tasks in the scope of f, which is its Spec and FromPrompt, sorted
// without case. A task an event started with nobody running it by hand has no person.
func (s *Store) Starters(ctx context.Context, f domain.TaskFilter) ([]string, error) {
	rows, err := s.db.Query(ctx, startersSQL, textOrNil(string(f.Spec)), f.FromPrompt, domain.EventStarterPrefix, sightKeys(f.Sight))
	if err != nil {
		return nil, fmt.Errorf("list starters: %w", err)
	}
	people, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list starters: %w", err)
	}
	return people, nil
}

// TaskRepositories lists the repositories that had a task in the scope of f, which is its Spec, FromPrompt and Sight,
// sorted by path without case.
func (s *Store) TaskRepositories(ctx context.Context, f domain.TaskFilter) ([]domain.Repo, error) {
	rows, err := s.db.Query(ctx, taskReposSQL, textOrNil(string(f.Spec)), f.FromPrompt, sightKeys(f.Sight))
	if err != nil {
		return nil, fmt.Errorf("list task repositories: %w", err)
	}
	repos, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Repo, error) {
		var r domain.Repo
		err := row.Scan(&r.Host, &r.Path)
		return r, err //nolint:wrapcheck // wrapped below
	})
	if err != nil {
		return nil, fmt.Errorf("list task repositories: %w", err)
	}
	return repos, nil
}

// NextTaskID gives the next task number. Numbers are never reused, but a number may go unused.
func (s *Store) NextTaskID(ctx context.Context) (domain.TaskID, error) {
	var n int64
	if err := s.db.QueryRow(ctx, "SELECT nextval('task_numbers')").Scan(&n); err != nil {
		return "", fmt.Errorf("next task number: %w", err)
	}
	return domain.TaskID(fmt.Sprint(n)), nil
}
