package main

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// seededQueue seeds the queue scene twice into a schema of its own, and gives its store and the time to read the
// machines at: a month on, as the local portal reads them long after it started.
func seededQueue(t *testing.T) (*store.Store, time.Time) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, pgtest.SchemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	now := time.Now().UTC()
	for range 2 {
		if err := seedQueue(ctx, db, now); err != nil {
			t.Fatal(err)
		}
	}
	return db, now.AddDate(0, 1, 0)
}

func TestTheQueueSceneSeedsOneLinkedMachineOfThreeSlotsWhoseRunningTaskHoldsTwo(t *testing.T) {
	db, later := seededQueue(t)
	ctx := context.Background()
	ms, err := db.Machines(ctx)
	if err != nil || len(ms) != 1 {
		t.Fatalf("machines %+v, %v; want the one queue machine, from two seeds", ms, err)
	}
	m := ms[0]
	if m.ID != queueMachine || m.Slots != 3 || m.Held != 2 || m.Running != 1 || m.State(later) != domain.MachineLinked {
		t.Errorf("machine %s reads %s with %d slots, %d held by %d running; want linked, 3, 2 and 1", m.ID, m.State(later), m.Slots, m.Held, m.Running)
	}
	on, err := db.TasksOn(ctx, queueMachine)
	if err != nil || len(on) != 1 || on[0].Boxes != 2 || on[0].State != domain.Running {
		t.Errorf("tasks on the queue machine %+v, %v; want one running task of 2 Boxes", on, err)
	}
	if w := domain.WaitOf(ms, later); w.Kind != domain.WaitSlotsTaken || len(w.Busy) != 1 || w.Busy[0] != queueMachine {
		t.Errorf("a queued task waits %+v; want every machine's slots taken, by the queue machine", w)
	}
}

func TestTheQueueSceneQueuesTheTaskHoldingOneSlotBehindTheOlderOneHoldingTwo(t *testing.T) {
	db, _ := seededQueue(t)
	ctx := context.Background()
	// A fresh schema numbers the scene's tasks 1, 2 and 3: the running one, the older queued one, the newer queued one.
	var queued []domain.Task
	for _, id := range []domain.TaskID{"2", "3"} {
		q, err := db.Load(ctx, id)
		if err != nil || q.State != domain.Queued {
			t.Fatalf("task %s: %+v, %v; want it queued", id, q, err)
		}
		queued = append(queued, q)
	}
	older, newer := queued[0], queued[1]
	if older.Slots() != 2 || newer.Slots() != 1 || !older.CreatedAt.Before(newer.CreatedAt) {
		t.Errorf("queued tasks hold %d and %d slots, started at %s and %s; want 2 and 1, the first older", older.Slots(), newer.Slots(), older.CreatedAt, newer.CreatedAt)
	}
}
