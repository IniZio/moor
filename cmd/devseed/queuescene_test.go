package main

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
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
	if m.ID != queueMachine || m.Slots != 3 || m.Running != 1 || m.State(later) != domain.MachineLinked {
		t.Errorf("machine %s reads %s with %d slots and %d running; want linked, 3 and 1", m.ID, m.State(later), m.Slots, m.Running)
	}
	on, err := db.TasksOn(ctx, queueMachine)
	if err != nil || len(on) != 1 || on[0].Boxes != 2 || on[0].State != domain.Running {
		t.Errorf("tasks on the queue machine %+v, %v; want one running task of 2 Boxes", on, err)
	}
	if ms[0].Room == nil {
		t.Fatalf("machine %s stored no room", queueMachine)
	}
	place := func(m domain.Machine) domain.Placement {
		return domain.Place(m.ID, *m.Room, []domain.PlaceTask{{ID: "2", Slots: 2}}).HeldBack(m.Short)
	}
	if w := domain.QueuedWait(ms, later, "2", 2, place); w.Kind != domain.WaitSlotsTaken || len(w.Busy) != 1 || w.Busy[0] != queueMachine {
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

func TestTheQueueSceneStoresTheRoomOfItsMachineSoTheQueuedTasksReadAsTheyDid(t *testing.T) {
	db, later := seededQueue(t)
	ms, err := db.Machines(context.Background())
	if err != nil || len(ms) != 1 || ms[0].Room == nil {
		t.Fatalf("machines %+v, %v; want the queue machine with a stored room", ms, err)
	}
	room := ms[0].Room
	if room.Slots != 3 || room.Free != 1 || !reflect.DeepEqual(room.Holders, []domain.TaskID{"1"}) || room.Proto != wire.Proto || room.Updating || room.Draining || room.Wake != nil {
		t.Errorf("room %+v; want 3 slots, 1 free, held by the running task 1, on the current protocol, taking tasks", room)
	}
	// A fresh schema numbers the scene's tasks 1, 2 and 3: the running one, the older queued one of 2 slots, the newer of 1.
	queue := []domain.PlaceTask{{ID: "2", Slots: 2}, {ID: "3", Slots: 1}}
	place := func(m domain.Machine) domain.Placement { return domain.Place(m.ID, *m.Room, queue).HeldBack(m.Short) }
	older := domain.QueuedWait(ms, later, "2", 2, place)
	if older.Kind != domain.WaitSlotsTaken || !reflect.DeepEqual(older.Holders, []domain.TaskID{"1"}) {
		t.Errorf("the older queued task waits %+v; want slots taken by the running task", older)
	}
	newer := domain.QueuedWait(ms, later, "3", 1, place)
	if newer.Kind != domain.WaitBehindQueued || newer.First != (domain.QueuedTask{ID: "2", Slots: 2}) {
		t.Errorf("the newer queued task waits %+v; want behind the older one of 2 slots", newer)
	}
}

func TestTheQueueSceneQueuesATaskOfFourSlotsThatTheMachineOfThreeNeverTakesWithoutHoldingTheOthersBack(t *testing.T) {
	db, later := seededQueue(t)
	ms, err := db.Machines(context.Background())
	if err != nil || len(ms) != 1 || ms[0].Room == nil {
		t.Fatalf("machines %+v, %v; want the queue machine with a stored room", ms, err)
	}
	// A fresh schema numbers the scene's tasks 1 to 4: the running one, the queued ones of 2 and 1 slots, and the one of 4.
	big, err := db.Load(context.Background(), "4")
	if err != nil || big.State != domain.Queued || big.Slots() != 4 {
		t.Fatalf("task 4: %+v, %v; want it queued and holding 4 slots", big, err)
	}
	queue := []domain.PlaceTask{{ID: "2", Slots: 2}, {ID: "3", Slots: 1}, {ID: "4", Slots: 4}}
	place := func(m domain.Machine) domain.Placement { return domain.Place(m.ID, *m.Room, queue).HeldBack(m.Short) }
	if w := domain.QueuedWait(ms, later, "4", 4, place); w.Kind != domain.WaitMachineSmall || w.Slots != 4 || !reflect.DeepEqual(w.Machines, []domain.RunnerID{queueMachine}) {
		t.Errorf("the task of 4 slots waits %+v; want a machine too small for it, the queue machine, with 4 slots", w)
	}
	if w := domain.QueuedWait(ms, later, "2", 2, place); w.Kind != domain.WaitSlotsTaken || !reflect.DeepEqual(w.Holders, []domain.TaskID{"1"}) {
		t.Errorf("the older queued task waits %+v beside the task of 4 slots; want slots taken by the running task", w)
	}
	if w := domain.QueuedWait(ms, later, "3", 1, place); w.Kind != domain.WaitBehindQueued || w.First != (domain.QueuedTask{ID: "2", Slots: 2}) {
		t.Errorf("the newer queued task waits %+v beside the task of 4 slots; want behind the older one of 2 slots", w)
	}
}
