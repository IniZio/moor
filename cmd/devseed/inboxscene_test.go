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

func TestTheSeededQuestionsAndTheProposalOfASavedTaskReachMiaTheLocalPortalSignsIn(t *testing.T) {
	ctx := context.Background()
	dsn := pgtest.SchemaDSN(t)
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	now := time.Now().UTC()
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
	var in domain.InboxInput
	for _, id := range ids {
		task, err := db.Load(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		asks, err := db.Asks(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		in.Tasks, in.Asks = append(in.Tasks, task), append(in.Asks, asks...)
	}
	watches, err := db.Watches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	in.Me, in.Now, in.Since = "Mia", now, now.AddDate(0, 0, -1)
	in.Aud = domain.Audience{Watches: watches, Push: func(domain.Repo) []domain.Person { return nil }, Named: func(domain.Ask) []domain.Person { return nil }}
	var waiting []string
	for _, it := range domain.InboxOf(in).Waiting {
		if it.Ask != nil {
			waiting = append(waiting, it.Ask.Key)
		}
	}
	for _, key := range []string{"r1", "p1", "s1"} {
		if !slices.Contains(waiting, key) {
			t.Errorf("the asks that wait on Mia are %q, want %q among them", waiting, key)
		}
	}
}
