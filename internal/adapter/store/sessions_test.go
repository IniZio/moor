package store

import (
	"context"
	"crypto/sha256"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func sessionOf(id domain.TaskID, run int64, at time.Time, bodies map[string]string) domain.SavedSession {
	s := domain.SavedSession{Task: id, Harness: "claude", Run: run, SavedAt: at}
	for p, b := range bodies {
		s.Files = append(s.Files, domain.SessionFile{Path: p, Size: int64(len(b)), Sum: sha256.Sum256([]byte(b))})
	}
	return s
}

func TestASecondSaveOfATasksSessionReplacesTheFirstAndGoesWithTheTask(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("1", "r1"))
	mustCreate(t, s, newTask("2", "r2"))
	at := time.Date(2026, 12, 26, 10, 42, 0, 0, time.UTC)
	first := sessionOf("1", 1, at, map[string]string{"projects/-workspace/a.jsonl": "turn 1\n"})
	if _, had, err := s.SaveSession(ctx, first); err != nil || had {
		t.Fatalf("the first save: had %v, %v", had, err)
	}
	if _, found, _ := s.SavedSession(ctx, "2"); found {
		t.Fatal("a task never saved reads a session")
	}
	second := sessionOf("1", 2, at.Add(time.Hour), map[string]string{"projects/-workspace/a.jsonl": "turn 1\nturn 2\n"})
	was, had, err := s.SaveSession(ctx, second)
	if err != nil || !had || !reflect.DeepEqual(was, first) {
		t.Fatalf("the second save replaced %+v (had %v, %v), want %+v", was, had, err, first)
	}
	got, found, err := s.SavedSession(ctx, "1")
	if err != nil || !found || !reflect.DeepEqual(got, second) {
		t.Fatalf("the task reads %+v (found %v, %v), want %+v", got, found, err, second)
	}
	if n := count(t, s, "SELECT count(*) FROM task_sessions WHERE task_id = '1'"); n != 1 {
		t.Fatalf("%d rows for one task, want one", n)
	}
	if _, err := s.pool.Exec(ctx, "DELETE FROM task_events WHERE task_id = '1'; DELETE FROM tasks WHERE id = '1'"); err != nil {
		t.Fatalf("delete the task: %v", err)
	}
	if n := count(t, s, "SELECT count(*) FROM task_sessions WHERE task_id = '1'"); n != 0 {
		t.Fatalf("%d rows of a deleted task", n)
	}
}
