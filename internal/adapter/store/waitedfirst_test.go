package store

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// queuedAt is a queued task made at second n, in a group of its own.
func queuedAt(id string, n int64) domain.Task {
	t := newTask(id, domain.Revision("r-"+id))
	t.Event.Group, t.CreatedAt = domain.EventGroup("g-"+id), time.Unix(n, 0)
	return t
}

// waitsForStartedAt is a task made at second n that waits for the tasks it started.
func waitsForStartedAt(id string, n int64) domain.Task {
	t := queuedAt(id, n)
	t.State, t.Awaits = domain.Waiting, domain.AwaitsStarted
	return t
}

func startedAt(id string, parent domain.TaskID, n int64) domain.Task {
	t := startedBy(id, parent)
	t.CreatedAt = time.Unix(n, 0)
	return t
}

func waiting(t *testing.T, s *Store, limit int) []domain.TaskID {
	t.Helper()
	got, err := s.WaitingTasks(context.Background(), limit)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAQueuedTaskAWaitingTaskWaitsForTakesTheOneFreeSlotBeforeAnOlderQueuedTask(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	for _, k := range []domain.Task{waitsForStartedAt("p", 1), queuedAt("old", 2), startedAt("map", "p", 3)} {
		mustCreate(t, s, k)
	}
	if got := waiting(t, s, 1); !slices.Equal(got, []domain.TaskID{"map"}) {
		t.Fatalf("one free slot goes to %v, want map, which p waits for", got)
	}
}

func TestAReopenedTaskQueuesAsOfItsReopenBehindTasksAlreadyWaiting(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	mustCreate(t, s, queuedAt("waits", 3))
	old := queuedAt("old", 1)
	old.LastSeq = 2
	moved, _ := json.Marshal(domain.StateData{From: domain.Done.String(), To: domain.Queued.String(), Reason: "reopened by mia"})
	reopened := domain.EventRow{Task: "old", Seq: 2, At: time.Unix(5, 0), Kind: domain.KindState, Data: moved}
	if _, err := s.Save(context.Background(), domain.TaskWrite{Task: old, Create: true, Events: []domain.EventRow{row("old", 1), reopened}}); err != nil {
		t.Fatal(err)
	}
	if got := waiting(t, s, 10); !slices.Equal(got, []domain.TaskID{"waits", "old"}) {
		t.Errorf("queued tasks are offered %v, want waits then old, which went back in the queue after waits", got)
	}
}

func TestQueuedTasksAreOfferedByTheAgeOfTheOldestTaskThatWaitsForThem(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	running := queuedAt("pr", 3)
	running.State = domain.Running
	asks := queuedAt("pp", 0)
	asks.State, asks.Awaits = domain.Waiting, domain.AwaitsPerson
	for _, k := range []domain.Task{
		waitsForStartedAt("pa", 1), running, asks, queuedAt("q", 4),
		startedAt("cb", "pb", 5), startedAt("ca", "pa", 6), startedAt("cr", "pr", 7), startedAt("cp", "pp", 8), queuedAt("h", 9),
	} {
		mustCreate(t, s, k)
	}
	pb := waitsForStartedAt("pb", 2)
	pb.LastSeq = 2
	handed, _ := json.Marshal(map[string]string{"text": domain.NoteText(domain.PhaseTaskStarted, "#h Project map")})
	noted := domain.EventRow{Task: "pb", Seq: 2, At: time.Unix(2, 0), Kind: domain.KindNote, Data: handed}
	if _, err := s.Save(context.Background(), domain.TaskWrite{Task: pb, Create: true, Events: []domain.EventRow{row("pb", 1), noted}}); err != nil {
		t.Fatal(err)
	}
	want := []domain.TaskID{"ca", "cb", "h", "q", "cr", "cp"}
	if got := waiting(t, s, 10); !slices.Equal(got, want) {
		t.Errorf("queued tasks are offered %v, want %v: each a waiting task waits for at its waiter's age, the rest at their own", got, want)
	}
}
