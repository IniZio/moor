package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// meetAtSave holds a retry that takes over a thread at its write until the other retry reaches its own, so the two
// writes run at once.
type meetAtSave struct {
	*store.Store
	gate *sync.WaitGroup
}

func (m meetAtSave) Save(ctx context.Context, w domain.TaskWrite) (domain.Task, error) {
	if w.TakesThreadOf != "" {
		m.gate.Done()
		m.gate.Wait()
	}
	return m.Store.Save(ctx, w) //nolint:wrapcheck // the test reads the store's error
}

// Two Retries of one thread pressed at once on two replicas make one task, which holds the thread. The other is refused
// in one sentence and makes no task, 30 times over.
func TestTwoRetriesOfOneThreadAtOnceMakeOneTaskThatHoldsTheThread(t *testing.T) {
	t.Parallel()
	a, _ := homeSecretApp(t)
	db := a.store()
	replicas := [2]*store.Store{}
	for i := range replicas {
		s, err := store.Open(context.Background(), a.dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		replicas[i] = s
	}
	for run := range 30 {
		old, key := endedThreadAt(t, a, run)
		var gate sync.WaitGroup
		gate.Add(2)
		ids, errs := [2]domain.TaskID{}, [2]error{}
		var wg sync.WaitGroup
		for i, s := range replicas {
			id, err := db.NextTaskID(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			ids[i] = id
			svc := task.New(meetAtSave{s, &gate}, systemClock{}, task.Config{KeepWindow: time.Hour})
			wg.Go(func() { _, errs[i] = svc.RetryAs(context.Background(), id, old, "Mia", "") })
		}
		wg.Wait()
		wantOneRetry(t, db, run, key, ids, errs)
	}
}

// endedThreadAt is a thread's task that the thread row of key holds, done and keeping its containers.
func endedThreadAt(t *testing.T, a *app, run int) (domain.TaskID, domain.ThreadKey) {
	t.Helper()
	db, ctx := a.store(), context.Background()
	id := threadOn(t, a, shopWeb)
	key := domain.ThreadKey{Surface: "slack", Ref: fmt.Sprintf("C1/%d.1", run)}
	holdThread(t, db, key, id)
	got, err := db.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	got.State, got.EndedAt, got.KeepUntil, got.Runner, got.Run = domain.Done, time.Now(), time.Now().Add(time.Hour), "r1", 1
	if _, err := db.Save(ctx, domain.TaskWrite{Task: got}); err != nil {
		t.Fatal(err)
	}
	return id, key
}

// wantOneRetry fails unless one retry of ids made its task, which the thread holds, and the other was refused as a
// retry of a thread retried already and made none.
func wantOneRetry(t *testing.T, db *store.Store, run int, key domain.ThreadKey, ids [2]domain.TaskID, errs [2]error) {
	t.Helper()
	won := -1
	for i, err := range errs {
		var refused *domain.StartRefusedError
		switch {
		case err == nil && won < 0:
			won = i
		case errors.As(err, &refused) && refused.Reason == domain.ThreadRetried:
			if _, err := db.Load(context.Background(), ids[i]); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("run %d: the refused retry %s made a task (%v)", run, ids[i], err)
			}
		default:
			t.Errorf("run %d: retry %s: %v, want one started and one refused with %q", run, ids[i], err, domain.ThreadRetried)
		}
	}
	th, _, err := db.Thread(context.Background(), key)
	if won < 0 || err != nil || th.Task != ids[won] {
		t.Errorf("run %d: the thread holds %q (%v), want the one retry made", run, th.Task, err)
	}
}

// holdThread opens the thread row of key and gives it task id, as a mention's start does.
func holdThread(t *testing.T, db *store.Store, key domain.ThreadKey, id domain.TaskID) {
	t.Helper()
	ctx := context.Background()
	if ok, err := db.OpenThread(ctx, key, domain.Thread{StartedBy: "Mia", Line: &domain.MessageData{}}, time.Now()); err != nil || !ok {
		t.Fatalf("open the thread: %v %v", ok, err)
	}
	if ok, err := db.StartThread(ctx, key, id); err != nil || !ok {
		t.Fatalf("start the thread: %v %v", ok, err)
	}
}
