package machine

import (
	"fmt"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// These tests hold the faults an independent review found in the sweep.

func TestAStrayKey23HoursOldStaysAndOne25HoursOldGoes(t *testing.T) {
	r := newSweepRig(t)
	young := r.blob("1", "23 hours", sweepNow.Add(-23*time.Hour))
	r.blob("1", "25 hours", sweepNow.Add(-25*time.Hour))
	rep := r.pass()
	r.wantKeys(young)
	if rep.KeysDeleted != 1 {
		t.Fatalf("report %+v, want the key a day old gone and the younger one kept", rep)
	}
}

func TestAStrayKeyWrittenAgainAfterTheListAndBeforeTheDeleteStays(t *testing.T) {
	r := newSweepRig(t)
	key := r.blob("1", "stray", sweepNow.Add(-25*time.Hour))
	r.blobs.onList = func(prefix string, _ int) {
		if prefix == key {
			r.blob("1", "stray", sweepNow)
		}
	}
	rep := r.pass()
	r.wantKeys(key)
	if rep.KeysDeleted != 0 {
		t.Fatalf("report %+v: the key was written again after the walk listed it", rep)
	}
}

// A save cut after its upload and before its row is retried, and the retry writes the same bytes to the same key. Its
// write and its row land after the sweep looked again at the key and before the delete.
func TestReviewLiveSessionRowNamesMissingKey(t *testing.T) {
	for _, age := range []time.Duration{17 * time.Minute, time.Hour, 23 * time.Hour} {
		t.Run(age.String(), func(t *testing.T) {
			r := newSweepRig(t)
			cut := r.blob("1", "turn 1", sweepNow.Add(-age))
			r.blobs.onDelete = func(key string) {
				if key != cut {
					return
				}
				r.blob("1", "turn 1", sweepNow)
				r.rows.save(domain.SavedSession{Task: "1", Run: 1, SavedAt: sweepNow, Files: []domain.SessionFile{
					{Path: "s", Size: int64(len("turn 1")), Sum: sumFor("turn 1")},
				}})
			}
			r.pass()
			if !r.blobs.has(cut) {
				t.Fatalf("the row of task 1 names %s, which the sweep deleted", cut)
			}
		})
	}
}

func TestARowWhoseTaskIDNoKeyCanHoldIsSkippedWithOneWarning(t *testing.T) {
	for _, id := range []domain.TaskID{"", "..", "1/2"} {
		t.Run(fmt.Sprintf("%q", id), func(t *testing.T) {
			r := newSweepRig(t)
			r.rows.save(domain.SavedSession{Task: id, SavedAt: sweepNow.Add(-40 * day)})
			r.saved("2", sweepNow.Add(-2*day), "named")
			rep := r.pass()
			r.wantKeys(keyFor("2", "named"))
			warned := len(r.log.attrs("session sweep: skip the row of a task id no session key can hold"))
			if !r.rows.has(id) || rep.RowsDeleted != 0 || warned != 1 {
				t.Fatalf("row kept %v, report %+v, %d warnings: want the row skipped with one warning", r.rows.has(id), rep, warned)
			}
		})
	}
}

func TestAPassThatHitsTheExpiredRowCapSaysMoreFollow(t *testing.T) {
	r := newSweepRig(t)
	for i := range sweepExpiredPerPass + 1 {
		r.rows.save(domain.SavedSession{Task: domain.TaskID(fmt.Sprintf("t%04d", i)), SavedAt: sweepNow.Add(-40 * day)})
	}
	first := r.pass()
	second := r.pass()
	if first.RowsDeleted != sweepExpiredPerPass || !first.More || second.RowsDeleted != 1 || second.More {
		t.Fatalf("first %+v, second %+v: a pass that took the cap must say more follow", first, second)
	}
}
