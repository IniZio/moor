package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func (s *Store) wantExpired(t *testing.T, before time.Time, limit int, want []domain.TaskID) {
	t.Helper()
	got, err := s.ExpiredSessions(context.Background(), before, limit)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the sessions saved before %v (limit %d) are %v, %v, want %v", before, limit, got, err, want)
	}
}

func (s *Store) wantRow(t *testing.T, id domain.TaskID, want bool) {
	t.Helper()
	if _, found, err := s.SavedSession(context.Background(), id); err != nil || found != want {
		t.Fatalf("task %s has a saved session: %v, %v, want %v", id, found, err, want)
	}
}

func TestSessionRowSweptAfterExpiry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-30 * 24 * time.Hour)
	for i, age := range map[string]time.Duration{"1": 40 * 24, "2": 10 * 24, "3": 30 * 24, "4": 31 * 24} {
		mustCreate(t, s, newTask(i, domain.Revision("r"+i)))
		s.mustSaveSession(t, sessionOf(domain.TaskID(i), 1, now.Add(-age*time.Hour), map[string]string{"a.jsonl": "turn " + i}), true)
	}
	s.wantExpired(t, cutoff, 10, []domain.TaskID{"1", "4"})
	s.wantExpired(t, cutoff, 1, []domain.TaskID{"1"})
	for _, c := range []struct {
		id   domain.TaskID
		want bool
	}{{"1", true}, {"1", false}, {"2", false}, {"3", false}, {"4", true}} {
		if got, err := s.DeleteExpiredSession(ctx, c.id, cutoff); err != nil || got != c.want {
			t.Fatalf("sweep of task %s deleted %v, %v, want %v", c.id, got, err, c.want)
		}
	}
	s.wantRow(t, "1", false)
	s.wantRow(t, "4", false)
	s.wantRow(t, "2", true)
	s.wantRow(t, "3", true)
	s.wantExpired(t, cutoff, 10, nil)
}

func TestASaveAfterTheSweepListedAnExpiredRowKeepsTheRow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-30 * 24 * time.Hour)
	mustCreate(t, s, newTask("1", "r1"))
	s.mustSaveSession(t, sessionOf("1", 1, now.Add(-40*24*time.Hour), map[string]string{"a.jsonl": "old"}), true)
	s.wantExpired(t, cutoff, 10, []domain.TaskID{"1"})
	fresh := sessionOf("1", 2, now, map[string]string{"a.jsonl": "new"})
	s.mustSaveSession(t, fresh, true)
	if got, err := s.DeleteExpiredSession(ctx, "1", cutoff); err != nil || got {
		t.Fatalf("the sweep deleted %v, %v the row a save just replaced", got, err)
	}
	s.wantSession(t, "1", fresh)
}

func TestTwoSweepsOfOneExpiredRowDeleteItOnce(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	mustCreate(t, s, newTask("1", "r1"))
	s.mustSaveSession(t, sessionOf("1", 1, now.Add(-40*24*time.Hour), map[string]string{"a.jsonl": "old"}), true)
	won := make(chan bool, 8)
	for range 8 {
		go func() {
			ok, err := s.DeleteExpiredSession(context.Background(), "1", now.Add(-30*24*time.Hour))
			if err != nil {
				t.Error(err)
			}
			won <- ok
		}()
	}
	wins := 0
	for range 8 {
		if <-won {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("%d of 8 sweeps say they deleted the row, want exactly one", wins)
	}
	s.wantRow(t, "1", false)
}
