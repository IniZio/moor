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

func (s *Store) mustSaveSession(t *testing.T, ss domain.SavedSession, want bool) {
	t.Helper()
	if wrote, err := s.SaveSession(context.Background(), ss); err != nil || wrote != want {
		t.Fatalf("the save of run %d wrote %v, %v, want %v", ss.Run, wrote, err, want)
	}
}

func (s *Store) wantSession(t *testing.T, id domain.TaskID, want domain.SavedSession) {
	t.Helper()
	got, found, err := s.SavedSession(context.Background(), id)
	if err != nil || !found || !reflect.DeepEqual(got, want) {
		t.Fatalf("the task reads %+v (found %v, %v), want %+v", got, found, err, want)
	}
}

func TestALaterRunsSaveReplacesTheSessionAndGoesWithTheTask(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("1", "r1"))
	mustCreate(t, s, newTask("2", "r2"))
	at := time.Date(2026, 12, 26, 10, 42, 0, 0, time.UTC)
	s.mustSaveSession(t, sessionOf("1", 1, at, map[string]string{"projects/-workspace/a.jsonl": "turn 1\n"}), true)
	if _, found, _ := s.SavedSession(ctx, "2"); found {
		t.Fatal("a task never saved reads a session")
	}
	second := sessionOf("1", 2, at.Add(time.Hour), map[string]string{"projects/-workspace/a.jsonl": "turn 1\nturn 2\n"})
	s.mustSaveSession(t, second, true)
	s.wantSession(t, "1", second)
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

func TestAnOlderRunsLateSaveLeavesTheNewerRunsSession(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	mustCreate(t, s, newTask("1", "r1"))
	at := time.Date(2026, 12, 26, 10, 42, 0, 0, time.UTC)
	newer := sessionOf("1", 3, at, map[string]string{"projects/-workspace/c.jsonl": "run 3\n"})
	s.mustSaveSession(t, newer, true)
	s.mustSaveSession(t, sessionOf("1", 2, at.Add(time.Minute), map[string]string{"projects/-workspace/b.jsonl": "run 2\n"}), false)
	s.wantSession(t, "1", newer)
	again := sessionOf("1", 3, at.Add(2*time.Minute), map[string]string{"projects/-workspace/c.jsonl": "run 3, later\n"})
	s.mustSaveSession(t, again, true)
	s.wantSession(t, "1", again)
}
