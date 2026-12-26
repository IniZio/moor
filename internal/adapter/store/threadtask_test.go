package store

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// threadTask stores a plain-prompt task a mention started on thread.
func threadTask(t *testing.T, s *Store, id string, thread domain.Thread, rows ...domain.EventRow) error {
	t.Helper()
	task := newTask(id, "")
	task.Repo, task.Spec, task.Event, task.Thread, task.LastSeq = shop, nil, nil, thread, int64(len(rows))
	for i := range rows {
		rows[i].Task = task.ID
	}
	_, err := s.Save(context.Background(), domain.TaskWrite{Task: task, Create: true, Events: rows})
	return err
}

func TestThreadTaskFindsTheTaskAMentionStarted(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	if err := threadTask(t, s, "on-issue", domain.ThreadOf(shop, 40)); err != nil {
		t.Fatal(err)
	}
	if err := threadTask(t, s, "on-pull", domain.ThreadOf(shop, 41)); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int]domain.TaskID{40: "on-issue", 41: "on-pull"} {
		if id, ok, err := s.ThreadTask(ctx, shop, n); err != nil || !ok || id != want {
			t.Errorf("ThreadTask(#%d) = %q, %v, %v; want %s", n, id, ok, err, want)
		}
	}
}

func TestAThreadNobodyStartedOnHasNoTask(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	if err := threadTask(t, s, "on-issue", domain.ThreadOf(shop, 40)); err != nil {
		t.Fatal(err)
	}
	if id, ok, err := s.ThreadTask(ctx, shop, 42); err != nil || ok {
		t.Errorf("ThreadTask(#42), a thread nobody started on = %q, %v, %v; want none", id, ok, err)
	}
	other := domain.Repo{Host: "github.com", Path: "acme/blog"}
	if id, ok, err := s.ThreadTask(ctx, other, 40); err != nil || ok {
		t.Errorf("ThreadTask on another repository's #40 = %q, %v, %v; want none", id, ok, err)
	}
	got, err := s.Load(ctx, "on-issue")
	if err != nil || got.Thread != domain.ThreadOf(shop, 40) {
		t.Errorf("the stored task's thread = %q, %v", got.Thread, err)
	}
}

func TestAPullRequestATaskOpenedStaysItsThread(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	ranTask(t, s, "opener", shop, nil, pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 3)))
	if id, ok, err := s.ThreadTask(ctx, shop, 3); err != nil || !ok || id != "opener" {
		t.Fatalf("ThreadTask(#3) = %q, %v, %v; want the task that opened it", id, ok, err)
	}
	if err := threadTask(t, s, "started", domain.ThreadOf(shop, 7), pullOutput(t, 1, domain.OutputPullRequest, pullURL(shop, 8))); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{7, 8} {
		if id, ok, err := s.ThreadTask(ctx, shop, n); err != nil || !ok || id != "started" {
			t.Errorf("ThreadTask(#%d) = %q, %v, %v; want the task started on #7, which opened #8", n, id, ok, err)
		}
	}
}

// One task per thread is the database's: a second task on the thread is not stored, whoever writes it and whenever.
func TestASecondTaskOnAThreadIsRefusedByTheDatabase(t *testing.T) {
	s := freshStore(t)
	thread := domain.ThreadOf(shop, 40)
	if err := threadTask(t, s, "first", thread); err != nil {
		t.Fatal(err)
	}
	if err := threadTask(t, s, "second", thread); !errors.Is(err, domain.ErrThreadTaken) {
		t.Fatalf("a second task on the thread = %v, want ErrThreadTaken", err)
	}
	if _, err := s.Load(context.Background(), "second"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the refused task was stored: %v", err)
	}
	if err := threadTask(t, s, "plain", ""); err != nil {
		t.Fatalf("a task on no thread: %v", err)
	}
	if err := threadTask(t, s, "plain-too", ""); err != nil {
		t.Fatalf("a second task on no thread: %v", err)
	}
}

func TestTwoTransactionsStartingOnOneThreadAtOnceStoreOneTask(t *testing.T) {
	s := freshStore(t)
	thread := domain.ThreadOf(shop, 40)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() {
			errs[i] = s.InTx(context.Background(), func(tx *Store) error {
				return threadTask(t, tx, "racer-"+string(rune('a'+i)), thread)
			})
		})
	}
	wg.Wait()
	won := 0
	for i, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, domain.ErrThreadTaken):
			t.Errorf("racer %d: %v, want ErrThreadTaken", i, err)
		}
	}
	if won != 1 {
		t.Fatalf("%d of %d transactions stored a task on one thread, want 1", won, len(errs))
	}
}

func TestTheWaitingDeliveryOfACommentIsFoundByItsMark(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	const mark = "(comment 555 by GitHub user 4242)"
	for _, ev := range []domain.InboundEvent{
		{Source: "github", DeliveryID: "d-1", Event: "issue_comment", Outcome: "waiting: not connected " + mark},
		{Source: "github", DeliveryID: "d-2", Event: "issue_comment", Outcome: "waiting: not connected (comment 5556 by GitHub user 4242)"},
	} {
		if _, err := s.RecordInbound(ctx, ev); err != nil {
			t.Fatal(err)
		}
		if err := s.FinishInbound(ctx, ev.Source, ev.DeliveryID, ev.Outcome); err != nil {
			t.Fatal(err)
		}
	}
	delivery, outcome, ok, err := s.WaitingDelivery(ctx, "github", mark)
	if err != nil || !ok || delivery != "d-1" || outcome != "waiting: not connected "+mark {
		t.Fatalf("WaitingDelivery = %q, %q, %v, %v; want d-1", delivery, outcome, ok, err)
	}
	if _, _, ok, err := s.WaitingDelivery(ctx, "github", "(comment 1 by GitHub user 1)"); err != nil || ok {
		t.Fatalf("a mark no delivery holds = %v, %v; want none", ok, err)
	}
}
