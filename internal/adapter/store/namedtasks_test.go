package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/domain/storetest"
)

var namedOn = time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)

func TestPostgresPassesTheNamedTaskContract(t *testing.T) {
	t.Parallel()
	storetest.RunNamedTasks(t, func(t *testing.T) storetest.NamedTaskSubject {
		s := freshStore(t)
		return storetest.NamedTaskSubject{Store: s, Session: func(t *testing.T, id domain.TaskID) { createTask(t, s, string(id)) }}
	})
}

func namedCount(t *testing.T, s *Store, where string) (n int) {
	t.Helper()
	rows, err := s.db.Query(context.Background(), "SELECT count(*) FROM named_tasks WHERE "+where)
	if err != nil || !rows.Next() {
		t.Fatalf("count named_tasks where %s: %v", where, err)
	}
	defer rows.Close()
	if err := rows.Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestANamedTaskIsKeptUnderItsSessionAndUpsertedByItsNumber(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	createTask(t, s, "t1")
	for _, number := range []int{0, 1, 0} {
		if _, err := s.NameTask(ctx, "t1", number, "Fix", "the button", namedOn); err != nil {
			t.Fatal(err)
		}
	}
	if got := namedCount(t, s, "session_id = 't1' AND done_at IS NULL AND result IS NULL AND output IS NULL"); got != 2 {
		t.Fatalf("%d open rows under t1, want 2", got)
	}
}

func TestANamedTaskDoneKeepsItsResultAndNamingItAgainReopensIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	createTask(t, s, "t1")
	if _, err := s.NameTask(ctx, "t1", 0, "Fix", "", namedOn); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishNamedTask(ctx, "t1", 1, "fixed", "https://x/1", namedOn); err != nil {
		t.Fatal(err)
	}
	if got := namedCount(t, s, "done_at IS NOT NULL AND result = 'fixed' AND output = 'https://x/1'"); got != 1 {
		t.Fatalf("%d done rows with their result, want 1", got)
	}
	if _, err := s.NameTask(ctx, "t1", 1, "Fix", "more", namedOn); err != nil {
		t.Fatal(err)
	}
	if got := namedCount(t, s, "done_at IS NULL AND result IS NULL AND output IS NULL"); got != 1 {
		t.Fatalf("%d reopened rows, want 1", got)
	}
}

func TestAnOldTaskRowReadsWithNoNamedTask(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	createTask(t, s, "t1")
	if _, err := s.Load(context.Background(), "t1"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.NamedTasks(context.Background(), "t1"); err != nil || len(got) != 0 {
		t.Fatalf("an old row lists %+v, %v, want none", got, err)
	}
}

func TestNamedTasksGoWithTheirSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	createTask(t, s, "t1")
	if _, err := s.NameTask(ctx, "t1", 0, "Fix", "", namedOn); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NameTask(ctx, "nobody", 0, "Fix", "", namedOn); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("naming in a session with no row gave %v, want ErrNotFound", err)
	}
	if _, err := s.db.Exec(ctx, "DELETE FROM task_events WHERE task_id = 't1'; DELETE FROM tasks WHERE id = 't1'"); err != nil {
		t.Fatal(err)
	}
	if got := namedCount(t, s, "true"); got != 0 {
		t.Fatalf("%d named tasks left after their session went, want 0", got)
	}
}
