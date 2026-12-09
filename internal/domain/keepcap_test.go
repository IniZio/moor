package domain_test

import (
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func endedAt(h int) time.Time { return time.Date(2026, 12, 9, h, 0, 0, 0, time.UTC) }

func TestAMachinePastItsCapReleasesTheTasksThatEndedEarliest(t *testing.T) {
	ts := []domain.Task{
		{ID: "d", State: domain.Done, EndedAt: endedAt(4)},
		{ID: "r", State: domain.Running},
		{ID: "a", State: domain.Failed, EndedAt: endedAt(1)},
		{ID: "c", State: domain.Unanswered, EndedAt: endedAt(3)},
		{ID: "b", State: domain.Done, EndedAt: endedAt(2)},
		{ID: "q", State: domain.Queued},
	}
	if got, want := domain.OverKept(ts, 2), []domain.TaskID{"a", "b"}; !slices.Equal(got, want) {
		t.Fatalf("over a cap of 2 = %v, want the two that ended earliest %v", got, want)
	}
	if got := domain.OverKept(ts, 4); len(got) != 0 {
		t.Fatalf("at the cap = %v, want none", got)
	}
}

func TestLiveTasksNeitherCountTowardTheCapNorAreReleasedByIt(t *testing.T) {
	var ts []domain.Task
	for _, s := range []domain.State{domain.Queued, domain.Starting, domain.Running, domain.Waiting, domain.Delivering} {
		ts = append(ts, domain.Task{ID: domain.TaskID(s.String()), State: s})
	}
	ts = append(ts, domain.Task{ID: "e", State: domain.Done, EndedAt: endedAt(1)})
	if got := domain.OverKept(ts, 1); len(got) != 0 {
		t.Fatalf("five live and one ended over a cap of 1 = %v, want none", got)
	}
	if got, want := domain.OverKept(ts[:5], 1), []domain.TaskID(nil); !slices.Equal(got, want) {
		t.Fatalf("live tasks alone = %v, want none", got)
	}
}

func TestTasksThatEndedAtTheSameTimeGoInTheOrderOfTheirIDs(t *testing.T) {
	ts := []domain.Task{
		{ID: "c", State: domain.Done, EndedAt: endedAt(1)},
		{ID: "a", State: domain.Done, EndedAt: endedAt(1)},
		{ID: "b", State: domain.Failed, EndedAt: endedAt(1)},
	}
	for range 3 {
		if got, want := domain.OverKept(ts, 1), []domain.TaskID{"a", "b"}; !slices.Equal(got, want) {
			t.Fatalf("a tie over a cap of 1 = %v, want %v", got, want)
		}
		ts = append(ts[1:], ts[0])
	}
}
