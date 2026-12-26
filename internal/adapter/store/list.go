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

// The filters are optional parameters: a NULL one narrows nothing, so one statement serves every combination.
// listWhere takes $1 to $7, and the count of matches reads the same seven.
const listWhere = `($1::text IS NULL OR spec_name = $1)
	AND (NOT $2::boolean OR spec_name IS NULL)
	AND ($3::text IS NULL OR started_by = $3)
	AND ($4::text[] IS NULL OR repo_host || '/' || repo_path = ANY($4))
	AND ($5::text[] IS NULL OR state = ANY($5))
	AND ($6::text IS NULL OR strpos(lower(coalesce(spec_name, split_part(prompt, E'\n', 1))), $6) > 0
		OR strpos(lower(repo_host || '/' || repo_path), $6) > 0 OR strpos(lower(started_by), $6) > 0
		OR EXISTS (SELECT 1 FROM people p WHERE p.forge_host || '/' || p.forge_user_id = t.started_by AND strpos(lower(p.login), $6) > 0))
	AND ($7::text[] IS NULL OR id = ANY($7))`

// listSQL adds $8 the limit, $9 and $10 the time and number of the cursor, and $11 whether only each saved task's newest stays. The cursor keeps the rows after it in the
// order of ORDER BY, which is a row comparison on the same three keys.
var listSQL = "SELECT " + strings.Join(taskColumns, ", ") + ", " + replacedBy + ` AS replaced_by FROM tasks t
WHERE ` + listWhere + `
	AND ($9::timestamptz IS NULL OR (created_at, length(id), id) < ($9, length($10::text), $10::text))
	AND (NOT $11::boolean OR (spec_name IS NOT NULL AND NOT EXISTS (
		SELECT 1 FROM tasks n WHERE n.spec_name = t.spec_name
			AND ($4::text[] IS NULL OR n.repo_host || '/' || n.repo_path = ANY($4))
			AND (n.created_at, length(n.id), n.id) > (t.created_at, length(t.id), t.id))))
ORDER BY created_at DESC, length(id) DESC, id DESC
LIMIT $8`

const countSQL = "SELECT count(*) FROM tasks t WHERE " + listWhere

const taskCountsSQL = `SELECT repo_host, repo_path, count(*), count(*) FILTER (WHERE state IN ('queued', 'starting', 'running', 'waiting', 'delivering')) FROM tasks
WHERE ($1::text[] IS NULL OR repo_host || '/' || repo_path = ANY($1))
GROUP BY repo_host, repo_path
ORDER BY lower(repo_path), repo_host`

func textOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// filterArgs lists the parameters of listWhere for f, with NULL for each filter that is left empty.
func filterArgs(f domain.TaskFilter) []any {
	var states []string
	if f.Group != "" {
		states = []string{}
		for _, st := range f.Group.States() {
			states = append(states, st.String())
		}
	}
	var ids []string
	if f.IDs != nil {
		ids = make([]string, len(f.IDs))
		for i, id := range f.IDs {
			ids[i] = string(id)
		}
	}
	return []any{textOrNil(string(f.Spec)), f.FromPrompt, textOrNil(string(f.StartedBy)), sightKeys(f.Sight), states, textOrNil(strings.ToLower(f.Text)), ids}
}

// listArgs lists the parameters of listSQL, one more row than limit to tell whether others follow.
func listArgs(f domain.TaskFilter, limit int) []any {
	var cursorAt, cursorID any
	if !f.Before.IsZero() {
		cursorAt, cursorID = f.Before.At, string(f.Before.ID)
	}
	return append(filterArgs(f), limit+1, cursorAt, cursorID, f.LatestOfSpec)
}

// ListTasks lists the tasks that match f, newest first, and how many match in all.
func (s *Store) ListTasks(ctx context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	items, err := s.listings(ctx, listArgs(f, limit))
	if err != nil {
		return domain.TaskList{}, err
	}
	out := domain.TaskList{Items: items}
	if len(items) > limit {
		out.Items, out.More = items[:limit], true
		last := out.Items[limit-1].Task
		out.Next = domain.TaskCursor{At: last.CreatedAt, ID: last.ID}
	}
	if err := s.db.QueryRow(ctx, countSQL, filterArgs(f)...).Scan(&out.Total); err != nil {
		return domain.TaskList{}, fmt.Errorf("count tasks: %w", err)
	}
	return out, s.addOutputs(ctx, out.Items)
}

func (s *Store) listings(ctx context.Context, args []any) ([]domain.TaskListing, error) {
	rows, err := s.db.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()
	var out []domain.TaskListing
	for rows.Next() {
		var replaced *string
		t, err := scanTaskWith(rows, &replaced)
		if err != nil {
			return nil, err
		}
		it := domain.TaskListing{Task: t}
		if replaced != nil {
			it.ReplacedBy = domain.TaskID(*replaced)
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	return out, nil
}

// A published row is read for its version, line and counts only, since its summary can be long.
const outputRowsSQL = `SELECT task_id, seq, at, kind,
	CASE WHEN kind = 'published' THEN json_build_object('version', data->'version', 'output', data->'output', 'rev', data->'rev', 'line', data->'line', 'raised', data->'raised', 'counts', data->'counts', 'worst', data->'worst') ELSE data END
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
		page := domain.NewestPublished(grouped[items[i].Task.ID])
		items[i].Page, items[i].Raised = page.Version, page.Raised
		items[i].Result = domain.ResultGist{Line: page.Line, Counts: page.Counts, Worst: page.Worst}
	}
	return nil
}

// TaskCounts is how many tasks each repository in sight had, and how many of them are live, in one query, sorted by
// path without case. A repository spelled two ways has a row for each.
func (s *Store) TaskCounts(ctx context.Context, sight domain.Sight) ([]domain.RepoTaskCount, error) {
	rows, err := s.db.Query(ctx, taskCountsSQL, sightKeys(sight))
	if err != nil {
		return nil, fmt.Errorf("count tasks per repository: %w", err)
	}
	counts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.RepoTaskCount, error) {
		var c domain.RepoTaskCount
		err := row.Scan(&c.Repo.Host, &c.Repo.Path, &c.Total, &c.Live)
		return c, err //nolint:wrapcheck // wrapped below
	})
	if err != nil {
		return nil, fmt.Errorf("count tasks per repository: %w", err)
	}
	return counts, nil
}

// NextTaskID gives the next task number. Numbers are never reused, but a number may go unused.
func (s *Store) NextTaskID(ctx context.Context) (domain.TaskID, error) {
	var n int64
	if err := s.db.QueryRow(ctx, "SELECT nextval('task_numbers')").Scan(&n); err != nil {
		return "", fmt.Errorf("next task number: %w", err)
	}
	return domain.TaskID(fmt.Sprint(n)), nil
}
