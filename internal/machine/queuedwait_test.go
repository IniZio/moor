package machine

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// queueStore is one linked machine of 3 slots with 2 held, and a queue.
type queueStore struct {
	holdersStore
	queue []domain.QueuedTask
}

func (s queueStore) WaitingQueue(context.Context) ([]domain.QueuedTask, error) { return s.queue, nil }

func TestAQueuedTaskBehindOneThatHoldsMoreSlotsWaitsBehindIt(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	m := domain.Machine{ID: "m1", PubKey: []byte("k"), Holder: "r1", HeardAt: now.Add(-time.Second), Running: 1, Slots: 3, Held: 2}
	queue := []domain.QueuedTask{{ID: "2039", Slots: 2}, {ID: "2040", Slots: 1}}
	svc := New(queueStore{holdersStore: holdersStore{m: m, on: []domain.Task{{ID: "1837", State: domain.Running, Boxes: 2}}}, queue: queue}, nil, fixedClock(now), "")

	w, err := svc.WaitingFor(context.Background(), domain.Task{ID: "2040", State: domain.Queued})
	if err != nil || w.Kind != domain.WaitBehindQueued || w.First != (domain.QueuedTask{ID: "2039", Slots: 2}) || len(w.Holders) != 0 {
		t.Errorf("the second queued task waits %+v (%v), want behind 2039 of 2 slots", w, err)
	}
	w, err = svc.WaitingFor(context.Background(), domain.Task{ID: "2039", State: domain.Queued, Boxes: 2})
	if err != nil || w.Kind != domain.WaitSlotsTaken || len(w.Holders) != 1 || w.Holders[0] != "1837" {
		t.Errorf("the first queued task waits %+v (%v), want slots taken by 1837", w, err)
	}
}
