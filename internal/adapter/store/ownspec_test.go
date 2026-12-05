package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func ownSpecWrite(id domain.TaskID) *domain.TaskSpecWrite {
	return &domain.TaskSpecWrite{File: domain.OwnSpecFile(id), Text: "name: p\n", By: "mia", At: specAt}
}

func createWithSpec(s *Store, task domain.Task) error {
	task.SpecVersion = 1
	_, err := s.Save(context.Background(), domain.TaskWrite{Task: task, Create: true, Events: []domain.EventRow{row(task.ID, 1)}, Spec: ownSpecWrite(task.ID)})
	return err
}

func TestATaskAndItsOwnSpecAreWrittenTogetherOrNotAtAll(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	if err := createWithSpec(s, newTask("a", "r1")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(ctx, "a"); err != nil || got.SpecVersion != 1 {
		t.Fatalf("task a: %+v, %v", got, err)
	}
	if v, err := s.TaskSpecAt(ctx, "task/a", 1); err != nil || v.Text != "name: p\n" || v.SavedBy != "mia" {
		t.Fatalf("spec of a: %+v, %v", v, err)
	}

	mustCreate(t, s, newTask("b", "r2"))
	if err := createWithSpec(s, newTask("b", "r3")); !errors.Is(err, domain.ErrExists) {
		t.Fatalf("a second task b: %v", err)
	}
	if n := count(t, s, "SELECT count(*) FROM task_specs WHERE file = 'task/b'"); n != 0 {
		t.Errorf("a refused task insert left %d spec rows", n)
	}

	saveTaskSpec(t, s, "task/c", 0, "name: earlier\n")
	if err := createWithSpec(s, newTask("c", "r4")); err == nil {
		t.Fatal("a task whose spec already has a version 1 was stored")
	}
	if _, err := s.Load(ctx, "c"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a refused spec insert left task c: %v", err)
	}
}

func TestATaskWrittenWithoutASpecVersionReadsAsVersionZero(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("old", "r1"))
	if _, err := s.db.Exec(ctx, "INSERT INTO tasks (id, repo_host, repo_path, prompt, started_by, state, version, last_seq, created_at) "+
		"VALUES ('older', 'forge.example', 'acme/shop', 'p', 'ann', 'queued', 1, 0, now())"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.TaskID{"old", "older"} {
		if got, err := s.Load(ctx, id); err != nil || got.SpecVersion != 0 {
			t.Errorf("task %s: %+v, %v", id, got, err)
		}
	}
	if _, err := s.TaskSpecAt(ctx, "task/old", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the spec of a task with none: %v", err)
	}
}

// A replica from before own specs reads and writes rows through its own column list, which lacks spec_version.
func TestAReplicaFromBeforeOwnSpecsReadsAndWritesARowWithASpecVersion(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	task := newTask("a", "r1")
	if err := createWithSpec(s, task); err != nil {
		t.Fatal(err)
	}
	old := slices.DeleteFunc(slices.Clone(taskColumns), func(c string) bool { return c == "spec_version" })
	rows, err := s.db.Query(ctx, "SELECT "+strings.Join(old, ", ")+" FROM tasks WHERE id = 'a'")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for rows.Next() {
		if _, err := rows.Values(); err != nil {
			t.Fatal(err)
		}
		read++
	}
	if rows.Close(); rows.Err() != nil || read != 1 {
		t.Fatalf("the old read: %d rows, %v", read, rows.Err())
	}
	stored, err := s.Load(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	stored.State = domain.Running
	args, err := taskArgs(stored, stored.Version+1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, "UPDATE tasks SET "+assignments(old[1:])+" WHERE id = $1", args[:len(old)]...); err != nil {
		t.Fatalf("the old write: %v", err)
	}
	got, err := s.Load(ctx, "a")
	if err != nil || got.State != domain.Running || got.SpecVersion != 1 {
		t.Fatalf("after the old write: %+v, %v", got, err)
	}
	if v, err := s.TaskSpecAt(ctx, "task/a", got.SpecVersion); err != nil || v.N != 1 {
		t.Fatalf("the spec after the old write: %+v, %v", v, err)
	}
}
