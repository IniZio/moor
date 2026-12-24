package machine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// holdersStore is one linked machine with the tasks on it.
type holdersStore struct {
	Store
	m  domain.Machine
	on []domain.Task
}

func (s holdersStore) Machines(context.Context) ([]domain.Machine, error) {
	return []domain.Machine{s.m}, nil
}

func (holdersStore) WaitingQueue(context.Context) ([]domain.QueuedTask, error) { return nil, nil }

func (s holdersStore) TasksOn(context.Context, domain.RunnerID) ([]domain.Task, error) {
	return s.on, nil
}

type fixedClock time.Time

func (c fixedClock) Now() time.Time { return time.Time(c) }

func TestTheTasksTakingTheSlotsLeaveOutATaskWaitingForTheTasksItStarted(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	m := domain.Machine{ID: "m1", PubKey: []byte("k"), Holder: "r1", HeardAt: now.Add(-time.Second), Running: 2}
	on := []domain.Task{
		{ID: "1837", State: domain.Running},
		{ID: "1848", State: domain.Waiting, Awaits: domain.AwaitsStarted},
		{ID: "1849", State: domain.Waiting, Awaits: domain.AwaitsPerson},
	}
	w, err := New(holdersStore{m: m, on: on}, nil, fixedClock(now), "").WaitingFor(context.Background(), domain.Task{ID: "1850"})
	if err != nil || w.Kind != domain.WaitSlotsTaken || !slices.Equal(w.Holders, []domain.TaskID{"1837", "1849"}) {
		t.Errorf("slots taken by %v (%s, %v), want 1837 and 1849: 1848 waits for the tasks it started and holds no slot", w.Holders, w.Kind, err)
	}
}
