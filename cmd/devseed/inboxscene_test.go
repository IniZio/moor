package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// waitingKeys seeds a schema and gives the keys of the asks that wait on Mia in its Inbox.
func waitingKeys(t *testing.T, now time.Time) []string {
	t.Helper()
	ctx := context.Background()
	dsn := pgtest.SchemaDSN(t)
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := run(ctx, dsn, testBlobs(t), now, 0); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, it := range domain.InboxOf(inboxInput(t, db, askTasks(t, dsn), now)).Waiting {
		if it.Ask != nil {
			keys = append(keys, it.Ask.Key)
		}
	}
	return keys
}

// askTasks is the tasks of the schema at dsn that hold an ask.
func askTasks(t *testing.T, dsn string) []domain.TaskID {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	rows, err := conn.Query(ctx, "SELECT DISTINCT task_id FROM asks WHERE task_id IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[domain.TaskID])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// inboxInput is what Mia's Inbox reads at now: the tasks of ids and their asks, and the watches, from db.
func inboxInput(t *testing.T, db *store.Store, ids []domain.TaskID, now time.Time) domain.InboxInput {
	t.Helper()
	ctx := context.Background()
	in := domain.InboxInput{Me: "Mia", Now: now, Since: now.AddDate(0, 0, -1)}
	for _, id := range ids {
		task, err := db.Load(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		asks, err := db.Asks(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		in.Tasks = append(in.Tasks, task)
		in.Asks = append(in.Asks, asks...)
	}
	watches, err := db.Watches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	in.Aud = domain.Audience{Watches: watches, Push: func(domain.Repo) []domain.Person { return nil }, Named: func(domain.Ask) []domain.Person { return nil }}
	return in
}

func TestTheSeededQuestionsAndTheProposalOfASavedTaskReachMiaTheLocalPortalSignsIn(t *testing.T) {
	waiting := waitingKeys(t, time.Now().UTC())
	for _, key := range []string{"r1", "p1", "s1"} {
		if !slices.Contains(waiting, key) {
			t.Errorf("the asks that wait on Mia are %q, want %q among them", waiting, key)
		}
	}
}
