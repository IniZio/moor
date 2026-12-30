package main

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// seededHosts seeds the queue scene and the host scene twice into a schema of its own.
func seededHosts(t *testing.T) (*store.Store, time.Time) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	now := time.Now().UTC()
	for range 2 {
		if err := seedQueue(ctx, db, now); err != nil {
			t.Fatal(err)
		}
		if err := seedHosts(ctx, db, now); err != nil {
			t.Fatal(err)
		}
	}
	return db, now
}

func TestTheHostSceneSeedsOneHostThatLacksKVMAndOneThatReportsNothing(t *testing.T) {
	db, now := seededHosts(t)
	queue, err := db.Machine(context.Background(), queueMachine)
	if err != nil {
		t.Fatal(err)
	}
	if queue.Can == nil || len(queue.Can.Stopping()) != 1 || queue.Can.Stopping()[0] != "/dev/kvm" || len(queue.Can.Short()) != 0 {
		t.Errorf("queue host can %+v; want facts that lack /dev/kvm and nothing else", queue.Can)
	}
	older, err := db.Machine(context.Background(), olderMachine)
	if err != nil {
		t.Fatal(err)
	}
	if older.Can != nil || older.HeardAt.IsZero() || older.State(now) != domain.MachineOffline {
		t.Errorf("older host can %+v, heard %s, %s; want no facts, once heard, offline", older.Can, older.HeardAt, older.State(now))
	}
}
