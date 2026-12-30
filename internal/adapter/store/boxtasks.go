package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/domain"
)

// boxTasksSQL reads, newest first, the tasks in sight $1 that may have a Box to list: those that live ($2), and the
// ended ones ($3) whose keep window is still open at $4. A task with no Box row has nothing to list.
var boxTasksSQL = "SELECT " + strings.Join(taskColumns, ", ") + ` FROM tasks t
WHERE ($1::text[] IS NULL OR repo_host || '/' || repo_path = ANY($1))
	AND (state = ANY($2) OR (state = ANY($3) AND (keep_until IS NULL OR keep_until > $4)))
	AND EXISTS (SELECT 1 FROM task_events e WHERE e.task_id = t.id AND e.kind = $5)
ORDER BY created_at DESC, length(id) DESC, id DESC`

// boxRowsOfSQL reads the Box rows of the tasks $1 that BoxRows reads for one, with $2 to $4 as boxRowKinds has them.
const boxRowsOfSQL = `SELECT task_id, seq, at, kind, data FROM task_events
WHERE task_id = ANY($1) AND ` + boxRowKinds + ` ORDER BY task_id, seq`

func endedStates() []string {
	var names []string
	for s := domain.Queued; s <= domain.Cancelled; s++ {
		if (domain.Task{State: s}).Ended() {
			names = append(names, s.String())
		}
	}
	return names
}

// BoxTasks lists the tasks the sight sees that may have a Box to list, newest first, each with its Box rows, in two
// statements however many tasks there are. domain.ListedBoxes decides which of their Boxes show.
func (s *Store) BoxTasks(ctx context.Context, sight domain.Sight, now time.Time) ([]domain.BoxedTask, error) {
	rows, err := s.db.Query(ctx, boxTasksSQL, sightKeys(sight), liveStates(), endedStates(), now, string(domain.KindBox))
	if err != nil {
		return nil, fmt.Errorf("tasks with Boxes: %w", err)
	}
	tasks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Task, error) { return scanTask(row) })
	if err != nil {
		return nil, fmt.Errorf("tasks with Boxes: %w", err)
	}
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = string(t.ID)
	}
	rows, err = s.db.Query(ctx, boxRowsOfSQL, ids, string(domain.KindBox), string(domain.KindNote), domain.PhaseReopened)
	if err != nil {
		return nil, fmt.Errorf("rows of the Boxes of the listed tasks: %w", err)
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.EventRow, error) {
		var r domain.EventRow
		err := row.Scan(&r.Task, &r.Seq, &r.At, &r.Kind, &r.Data)
		r.At = r.At.UTC()
		return r, err //nolint:wrapcheck // wrapped below with the query's name
	})
	if err != nil {
		return nil, fmt.Errorf("rows of the Boxes of the listed tasks: %w", err)
	}
	byTask := map[domain.TaskID][]domain.EventRow{}
	for _, r := range found {
		byTask[r.Task] = append(byTask[r.Task], r)
	}
	out := make([]domain.BoxedTask, len(tasks))
	for i, t := range tasks {
		out[i] = domain.BoxedTask{Task: t, Rows: byTask[t.ID]}
	}
	return out, nil
}
