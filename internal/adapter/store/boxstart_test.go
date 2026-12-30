package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// oldStart is how a portal copy that does not read box_id takes a slot for a queued task.
func oldStart(ctx context.Context, s *Store, id domain.TaskID, host string) error {
	_, err := s.pool.Exec(ctx, "UPDATE tasks SET state = 'starting', machine_id = $2, run = run + 1 WHERE id = $1", string(id), host)
	return err //nolint:wrapcheck // a test helper
}

// queuedInBox is a store with kai's Box api running on m1, task 41 queued in it and 42 queued in no Box.
func queuedInBox(t *testing.T) (*Store, domain.Box, time.Time) {
	t.Helper()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	b, err := s.MakeBox(ctx, domain.Box{Owner: "kai", Name: "api", State: domain.HeldBoxCreating, CreatedAt: at, ChangedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetBoxState(ctx, b.Key, "m1", domain.HeldBoxRunning, at); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.TaskID{"41", "42"} {
		task := domain.Task{ID: id, Repo: domain.Repo{Host: "github.com", Path: "acme/app"}, Prompt: "p", State: domain.Queued, LastSeq: 1, CreatedAt: at}
		if id == "41" {
			task.InBox = b.Key
		}
		if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: []domain.EventRow{{Task: id, Seq: 1, At: at, Kind: domain.KindState, Data: []byte("{}")}}}); err != nil {
			t.Fatal(err)
		}
	}
	return s, b, at
}

func TestATaskInAHeldBoxStartsOnlyOnItsHostOnceTheBoxNamesIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, b, at := queuedInBox(t)
	if err := oldStart(ctx, s, "41", "m1"); err == nil {
		t.Fatal("a copy that does not read box_id started task 41 while Box api names no task")
	}
	if err := s.ClaimBox(ctx, b.Key, "41", at); err != nil {
		t.Fatal(err)
	}
	if err := oldStart(ctx, s, "41", "m2"); err == nil {
		t.Fatal("task 41 started on m2, away from its Box on m1")
	}
	if err := oldStart(ctx, s, "41", "m1"); err != nil {
		t.Errorf("task 41 on its Box's host once the Box names it: %v", err)
	}
	if err := oldStart(ctx, s, "42", "m2"); err != nil {
		t.Errorf("a task in no Box: %v", err)
	}
}
