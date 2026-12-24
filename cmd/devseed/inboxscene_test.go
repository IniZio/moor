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
	if err := run(ctx, dsn, now, 0); err != nil {
		t.Fatal(err)
	}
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
	var keys []string
	for _, it := range domain.InboxOf(in).Waiting {
		if it.Ask != nil {
			keys = append(keys, it.Ask.Key)
		}
	}
	return keys
}

func TestTheSeededQuestionsAndTheProposalOfASavedTaskReachMiaTheLocalPortalSignsIn(t *testing.T) {
	waiting := waitingKeys(t, time.Now().UTC())
	for _, key := range []string{"r1", "p1", "s1"} {
		if !slices.Contains(waiting, key) {
			t.Errorf("the asks that wait on Mia are %q, want %q among them", waiting, key)
		}
	}
}
