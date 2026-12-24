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

// must gives v for the test t to use, and fails t when err is not nil: must(f())(t).
func must[T any](v T, err error) func(t *testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// waitingKeys seeds a schema and gives the keys of the asks that wait on Mia in its Inbox.
func waitingKeys(t *testing.T, now time.Time) []string {
	t.Helper()
	ctx := context.Background()
	dsn := pgtest.SchemaDSN(t)
	db := must(store.Open(ctx, dsn))(t)
	t.Cleanup(db.Close)
	if err := run(ctx, dsn, now, 0); err != nil {
		t.Fatal(err)
	}
	conn := must(pgx.Connect(ctx, dsn))(t)
	t.Cleanup(func() { _ = conn.Close(ctx) })
	ids := must(pgx.CollectRows(must(conn.Query(ctx, "SELECT DISTINCT task_id FROM asks WHERE task_id IS NOT NULL"))(t), pgx.RowTo[domain.TaskID]))(t)
	in := domain.InboxInput{Me: "Mia", Now: now, Since: now.AddDate(0, 0, -1)}
	for _, id := range ids {
		in.Tasks = append(in.Tasks, must(db.Load(ctx, id))(t))
		in.Asks = append(in.Asks, must(db.Asks(ctx, id))(t)...)
	}
	in.Aud = domain.Audience{Watches: must(db.Watches(ctx))(t), Push: func(domain.Repo) []domain.Person { return nil }, Named: func(domain.Ask) []domain.Person { return nil }}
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
