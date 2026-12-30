package store

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A replica from before person_waits writes rows through its own column list during a rollout.
func TestAReplicaFromBeforePersonWaitsMakesARowAPersonWaitsOnAndKeepsTheValueOfARowItUpdates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	old, lineUp := beforeColumn(t, "person_waits")
	made := newTask("old", "r1")
	args, err := taskArgs(made, 1)
	if err != nil {
		t.Fatal(err)
	}
	insert := "INSERT INTO tasks (" + strings.Join(old, ", ") + ") VALUES (" + placeholders(len(old)) + ")"
	if _, err := s.db.Exec(ctx, insert, lineUp(args)...); err != nil {
		t.Fatalf("the old insert: %v", err)
	}
	if got, err := s.Load(ctx, "old"); err != nil || !got.PersonWaits {
		t.Fatalf("the row the old replica made: %+v, %v, want one a person waits on, which keeps today's order", got, err)
	}
	bot := newTask("bot", "r2")
	stored := mustCreate(t, s, bot)
	stored.State = domain.Running
	if args, err = taskArgs(stored, stored.Version+1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, "UPDATE tasks SET "+assignments(old[1:])+" WHERE id = $1", lineUp(args)...); err != nil {
		t.Fatalf("the old write: %v", err)
	}
	if got, err := s.Load(ctx, "bot"); err != nil || got.State != domain.Running || got.PersonWaits {
		t.Fatalf("after the old write: %+v, %v, want running and still no person waiting", got, err)
	}
}
