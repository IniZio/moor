package store

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/IniZio/moor/internal/domain"
)

// countingDB counts the statements a store sends.
type countingDB struct {
	executor
	n *int
}

func (c countingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	*c.n++
	return c.executor.Query(ctx, sql, args...) //nolint:wrapcheck // a pass-through that only counts
}

func (c countingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	*c.n++
	return c.executor.QueryRow(ctx, sql, args...)
}

func (c countingDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	*c.n++
	return c.executor.Exec(ctx, sql, args...) //nolint:wrapcheck // a pass-through that only counts
}

// boxSeed is where a task of a test stands: its repository, its state and when its keep window ends.
type boxSeed struct {
	repo  string
	state domain.State
	keep  time.Time
}

func boxTask(t *testing.T, s *Store, id string, seed boxSeed, rows ...string) {
	t.Helper()
	task := newTask(id, domain.Revision("r"+id))
	task.Repo.Path = domain.RepoPath(seed.repo)
	task.State, task.KeepUntil, task.Runner = seed.state, seed.keep, "m1"
	n, _ := strconv.Atoi(id)
	task.CreatedAt = time.Unix(int64(100+n), 0)
	var events []domain.EventRow
	for i, data := range rows {
		events = append(events, domain.EventRow{Task: task.ID, Seq: int64(i + 1), At: time.Unix(int64(i+1), 0), Kind: domain.KindBox, Data: json.RawMessage(data)})
	}
	task.LastSeq = int64(max(len(events), 1))
	if len(events) == 0 {
		events = append(events, row(task.ID, 1))
	}
	if _, err := s.Save(context.Background(), domain.TaskWrite{Task: task, Create: true, Events: events}); err != nil {
		t.Fatal(err)
	}
}

func boxedIDs(got []domain.BoxedTask) []string {
	var ids []string
	for _, b := range got {
		ids = append(ids, string(b.Task.ID))
	}
	return ids
}

// The Boxes list reads the tasks a person sees, newest first, whose Boxes may be listed: tasks that live, and ended
// ones whose keep window is open. A task of a repository out of sight, a task with no Box and an ended task past its
// keep window are not read.
func TestBoxTasksAreTheTasksInSightThatMayHaveABoxListed(t *testing.T) {
	t.Parallel()
	ctx, s, now := context.Background(), freshStore(t), time.Unix(5000, 0)
	ready := `{"state":"ready"}`
	boxTask(t, s, "1", boxSeed{"acme/shop", domain.Running, time.Time{}}, ready)
	boxTask(t, s, "2", boxSeed{"acme/api", domain.Done, now.Add(time.Hour)}, `{"state":"asleep"}`)
	boxTask(t, s, "3", boxSeed{"acme/secret", domain.Running, time.Time{}}, ready)
	boxTask(t, s, "4", boxSeed{"acme/shop", domain.Done, now.Add(-time.Hour)}, ready)
	boxTask(t, s, "5", boxSeed{"acme/shop", domain.Running, time.Time{}})
	boxTask(t, s, "6", boxSeed{"acme/shop", domain.Cancelled, time.Time{}}, ready)
	boxTask(t, s, "7", boxSeed{"acme/shop", domain.Done, time.Time{}}, ready)
	two := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{
		{Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}}, {Repo: domain.Repo{Host: "forge.example", Path: "acme/api"}},
	}, FetchedAt: now}, "forge", now)
	got, err := s.BoxTasks(ctx, two, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"7", "2", "1"}; !slices.Equal(boxedIDs(got), want) {
		t.Errorf("tasks %v, want %v", boxedIDs(got), want)
	}
	if len(got) == 3 && len(got[1].Rows) != 1 {
		t.Errorf("task 2 came with %d rows, want its one Box row", len(got[1].Rows))
	}
	if all, err := s.BoxTasks(ctx, domain.Sight{}, now); err != nil || !slices.Contains(boxedIDs(all), "3") {
		t.Errorf("a sight of everything reads %v (%v), want task 3 too", boxedIDs(all), err)
	}
}

// The statements a read sends do not grow with the tasks it reads.
func TestBoxTasksSendTheSameStatementsForOneTaskAndForMany(t *testing.T) {
	t.Parallel()
	ctx, s, now := context.Background(), freshStore(t), time.Unix(5000, 0)
	var n int
	counted := &Store{pool: s.pool, db: countingDB{executor: s.db, n: &n}}
	count := func() int {
		n = 0
		if _, err := counted.BoxTasks(ctx, domain.Sight{}, now); err != nil {
			t.Fatal(err)
		}
		return n
	}
	boxTask(t, s, "1", boxSeed{"acme/shop", domain.Running, time.Time{}}, `{"state":"ready"}`)
	one := count()
	for _, id := range []string{"2", "3", "4", "5", "6"} {
		boxTask(t, s, id, boxSeed{"acme/shop", domain.Running, time.Time{}}, `{"state":"ready"}`, `{"name":"ui","state":"asleep"}`)
	}
	if many := count(); many != one || one > 2 {
		t.Errorf("one task took %d statements and six took %d, want the same and at most 2", one, many)
	}
}
