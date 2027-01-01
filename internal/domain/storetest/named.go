package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// NamedTaskStore keeps the tasks the agent names under a session.
type NamedTaskStore interface {
	// NameTask names or renames the session's task of number, and number 0 names a new one with the next number. It
	// gives the task as stored.
	NameTask(ctx context.Context, session domain.TaskID, number int, title, ask string, at time.Time) (domain.NamedTask, error)
	// FinishNamedTask finishes the session's task of number, domain.ErrNotFound when it has none.
	FinishNamedTask(ctx context.Context, session domain.TaskID, number int, result, output string, at time.Time) (domain.NamedTask, error)
	// NamedTasks lists the session's tasks in number order.
	NamedTasks(ctx context.Context, session domain.TaskID) ([]domain.NamedTask, error)
}

// NamedTaskSubject is one empty store and a way to make the session rows a database requires.
type NamedTaskSubject struct {
	Store   NamedTaskStore
	Session func(t *testing.T, id domain.TaskID)
}

// RunNamedTasks runs every named task case on a fresh subject.
func RunNamedTasks(t *testing.T, fresh func(t *testing.T) NamedTaskSubject) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, NamedTaskStore)
	}{
		{"a session nobody named a task in lists none", namedNone},
		{"number 0 names a task with the next number from 1", namedNext},
		{"naming a number again updates its title and ask and keeps when it was named", namedUpsert},
		{"finishing twice keeps the first done time and the second result", namedDoneTwice},
		{"naming a done number again reopens it", namedReopen},
		{"a blank title, a blank result and an unnamed number are refused", namedRefused},
		{"two sessions number their tasks apart", namedApart},
		{"naming a number the session does not have is refused as not found and adds no task", namedUnknownNumber},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := fresh(t)
			s.Session(t, "t1")
			s.Session(t, "t2")
			c.run(t, s.Store)
		})
	}
}

var namedAt = time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)

func named(t *testing.T, s NamedTaskStore, session domain.TaskID, number int, title string, after time.Duration) domain.NamedTask {
	t.Helper()
	got, err := s.NameTask(context.Background(), session, number, title, "ask of "+title, namedAt.Add(after))
	if err != nil {
		t.Fatalf("name %q in %s: %v", title, session, err)
	}
	return got
}

func finished(t *testing.T, s NamedTaskStore, session domain.TaskID, number int, result string, after time.Duration) domain.NamedTask {
	t.Helper()
	got, err := s.FinishNamedTask(context.Background(), session, number, result, "", namedAt.Add(after))
	if err != nil {
		t.Fatalf("finish %d in %s: %v", number, session, err)
	}
	return got
}

func namedList(t *testing.T, s NamedTaskStore, session domain.TaskID) []domain.NamedTask {
	t.Helper()
	got, err := s.NamedTasks(context.Background(), session)
	if err != nil {
		t.Fatalf("list the tasks of %s: %v", session, err)
	}
	return got
}

func namedNone(t *testing.T, s NamedTaskStore) {
	if got := namedList(t, s, "t1"); len(got) != 0 {
		t.Fatalf("listed %+v, want none", got)
	}
}

func namedNext(t *testing.T, s NamedTaskStore) {
	a, b := named(t, s, "t1", 0, "A", 0), named(t, s, "t1", 0, "B", 0)
	if a.Number != 1 || b.Number != 2 || a.Session != "t1" {
		t.Fatalf("numbered %d and %d in %q, want 1 and 2 in t1", a.Number, b.Number, a.Session)
	}
	if got := namedList(t, s, "t1"); len(got) != 2 || got[0].Title != "A" || got[1].Title != "B" {
		t.Fatalf("listed %+v, want A then B", got)
	}
}

func namedUpsert(t *testing.T, s NamedTaskStore) {
	named(t, s, "t1", 0, "Fix", 0)
	got := named(t, s, "t1", 1, "Fix login", time.Hour)
	list := namedList(t, s, "t1")
	if len(list) != 1 || list[0] != got || got.Title != "Fix login" || got.Ask != "ask of Fix login" || !got.NamedAt.Equal(namedAt) || got.Done() {
		t.Fatalf("got %+v, listed %+v, want one open task named at the first time", got, list)
	}
}

func namedDoneTwice(t *testing.T, s NamedTaskStore) {
	named(t, s, "t1", 0, "Fix", 0)
	finished(t, s, "t1", 1, "fixed", time.Hour)
	got := finished(t, s, "t1", 1, "fixed for good", 2*time.Hour)
	if !got.Done() || !got.DoneAt.Equal(namedAt.Add(time.Hour)) || got.Result != "fixed for good" {
		t.Fatalf("finished twice %+v, want the first time and the second result", got)
	}
}

func namedReopen(t *testing.T, s NamedTaskStore) {
	named(t, s, "t1", 0, "Fix", 0)
	finished(t, s, "t1", 1, "fixed", time.Hour)
	got := named(t, s, "t1", 1, "Fix", 2*time.Hour)
	if got.Done() || got.Result != "" || len(namedList(t, s, "t1")) != 1 {
		t.Fatalf("named again %+v, want it open with no result", got)
	}
}

func namedRefused(t *testing.T, s NamedTaskStore) {
	ctx := context.Background()
	if _, err := s.NameTask(ctx, "t1", 0, " ", "", namedAt); !errors.Is(err, domain.ErrBadNamedTask) {
		t.Errorf("a blank title gave %v", err)
	}
	named(t, s, "t1", 0, "Fix", 0)
	if _, err := s.FinishNamedTask(ctx, "t1", 1, " ", "", namedAt); !errors.Is(err, domain.ErrBadNamedTask) {
		t.Errorf("a blank result gave %v", err)
	}
	if _, err := s.FinishNamedTask(ctx, "t1", 7, "done", "", namedAt); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("finishing an unnamed number gave %v", err)
	}
}

func namedUnknownNumber(t *testing.T, s NamedTaskStore) {
	named(t, s, "t1", 0, "A", 0)
	named(t, s, "t1", 0, "B", 0)
	if _, err := s.NameTask(context.Background(), "t1", 5, "Far", "", namedAt); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("naming number 5 of two gave %v, want not found", err)
	}
	if got := namedList(t, s, "t1"); len(got) != 2 {
		t.Fatalf("listed %+v, want only the two named tasks", got)
	}
	if next := named(t, s, "t1", 0, "C", 0); next.Number != 3 {
		t.Errorf("the next new task is %d, want 3", next.Number)
	}
}

func namedApart(t *testing.T, s NamedTaskStore) {
	named(t, s, "t1", 0, "One", 0)
	if two := named(t, s, "t2", 0, "Two", 0); two.Number != 1 {
		t.Errorf("t2 numbered its first task %d, want 1", two.Number)
	}
	if one, two := namedList(t, s, "t1"), namedList(t, s, "t2"); len(one) != 1 || one[0].Title != "One" || len(two) != 1 || two[0].Title != "Two" {
		t.Errorf("t1 holds %+v and t2 holds %+v", one, two)
	}
}
