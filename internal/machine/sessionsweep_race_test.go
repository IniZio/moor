package machine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A save writes its files again when an earlier save wrote them: the keys are named by content. These tests have the
// new save land at each point the sweep leaves open, with one key shared by the old and the new save.

func TestASaveWritingASharedKeyAfterTheWalkListedItKeepsThatKey(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-day), "a")
	shared := r.blob("1", "shared", sweepNow.Add(-2*day))
	r.blobs.onList = func(prefix string, call int) {
		// The walk listed the shared key as old and read the row, which names only a. Its recheck is the second list.
		if call != 2 || prefix != shared {
			return
		}
		r.blob("1", "b", sweepNow)
		r.blob("1", "shared", sweepNow)
		r.rows.save(domain.SavedSession{Task: "1", Run: 2, SavedAt: sweepNow, Files: []domain.SessionFile{
			{Path: "s", Sum: sumFor("shared")}, {Path: "b", Sum: sumFor("b")},
		}})
	}
	r.pass()
	r.wantKeys(keyFor("1", "a"), shared, keyFor("1", "b"))
	r.blobs.onList = nil
	r.clock.advance(time.Hour)
	r.pass()
	r.wantKeys(shared, keyFor("1", "b"))
}

func TestASaveLandingAfterTheRowWentKeepsTheKeysItSharesAndWrites(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "gone", "shared")
	shared := keyFor("1", "shared")
	r.sweep.Rows = &afterRows{sweepRows: r.rows, afterDelete: func() {
		r.blob("1", "shared", sweepNow)
		r.blob("1", "new", sweepNow)
		r.rows.save(domain.SavedSession{Task: "1", Run: 2, SavedAt: sweepNow, Files: []domain.SessionFile{
			{Path: "s", Sum: sumFor("shared")}, {Path: "n", Sum: sumFor("new")},
		}})
	}}
	rep := r.pass()
	r.wantKeys(shared, keyFor("1", "new"))
	if !r.rows.has("1") || rep.RowsDeleted != 1 || rep.KeysDeleted != 1 {
		t.Fatalf("the new save's row must stay and only the old save's own key go: %+v", rep)
	}
}

func TestASaveWritingASharedKeyAfterTheRowWentButBeforeItsRecheckKeepsIt(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "gone", "shared")
	shared := keyFor("1", "shared")
	r.blobs.onList = func(prefix string, call int) {
		if prefix == shared {
			r.blob("1", "shared", sweepNow)
		}
	}
	r.pass()
	if !r.blobs.has(shared) || r.blobs.has(keyFor("1", "gone")) {
		t.Fatalf("keys %v: the shared key was written again before the delete and must stay", r.blobs.keys())
	}
}

var errDown = errors.New("the database is down")

// listedRows lists the expired rows it was given, the list another replica took before this one's turn.
type listedRows struct {
	*sweepRows
	ids []domain.TaskID
}

func (r listedRows) ExpiredSessions(context.Context, time.Time, int) ([]domain.TaskID, error) {
	return r.ids, nil
}

func TestAReplicaWithTheSameListOfExpiredRowsAfterAnotherDeletedThemDeletesNothingAndFailsNot(t *testing.T) {
	r := newSweepRig(t)
	var ids []domain.TaskID
	for i := range 8 {
		id := domain.TaskID(fmt.Sprintf("%d", i))
		ids = append(ids, id)
		r.saved(id, sweepNow.Add(-40*day), "x"+string(id), "y"+string(id))
	}
	other := r.sweeper()
	other.Rows = listedRows{sweepRows: r.rows, ids: ids}
	first, second := r.pass(), other.Pass(context.Background())
	r.wantKeys()
	if first.RowsDeleted != 8 || first.Failed != 0 || second.RowsDeleted != 0 || second.KeysDeleted != 0 || second.Failed != 0 {
		t.Fatalf("first %+v, second %+v: the second replica listed rows the first had deleted", first, second)
	}
}

type afterRows struct {
	*sweepRows
	afterDelete func()
}

func (r *afterRows) DeleteExpiredSession(ctx context.Context, id domain.TaskID, before time.Time) (bool, error) {
	gone, err := r.sweepRows.DeleteExpiredSession(ctx, id, before)
	if gone {
		r.afterDelete()
	}
	return gone, err
}

func TestTheSweepNeitherListsNorDeletesWhatIsNotUnderSessionsSlash(t *testing.T) {
	r := newSweepRig(t)
	old := sweepNow.Add(-400 * day)
	sum := sumFor("x").String()
	outside := []string{
		domain.ResultBlobKey("1", sumFor("x")),
		"results/sessions/1/" + sum,
		"sessions-old/x",
		"sessions-old/1/" + sum,
		"sessions/../results/x",
		"sessions/../" + sum,
		"sessions/./" + sum,
		"Sessions/1/" + sum,
		"sessions",
		"x",
	}
	for _, k := range outside {
		r.blobs.put(k, 1, old)
	}
	r.saved("2", sweepNow.Add(-40*day), "expired")
	r.blob("3", "stray", old)
	for range 3 {
		r.pass()
	}
	for _, k := range outside {
		if !r.blobs.has(k) {
			t.Errorf("the sweep deleted %q", k)
		}
	}
	if r.blobs.has(keyFor("2", "expired")) || r.blobs.has(keyFor("3", "stray")) || len(r.blobs.keys()) != len(outside) {
		t.Fatalf("the sweep left %v, want only the keys it has no business with", r.blobs.keys())
	}
	r.wantOnlySessionsSlashTouched()
}

// wantOnlySessionsSlashTouched fails for each list or delete the sweep made outside sessions/.
func (r *sweepRig) wantOnlySessionsSlashTouched() {
	r.t.Helper()
	for _, p := range r.blobs.prefixes {
		if !strings.HasPrefix(p, "sessions/") {
			r.t.Errorf("the sweep listed %q", p)
		}
	}
	for _, e := range r.trail.all() {
		if k, ok := strings.CutPrefix(e, "blob "); ok && !strings.HasPrefix(k, "sessions/") {
			r.t.Errorf("the sweep deleted %q", k)
		}
	}
}

func TestADatabaseReadErrorDeletesNothing(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "expired")
	r.blob("2", "stray of a task whose row cannot be read", sweepNow.Add(-day))
	r.saved("3", sweepNow.Add(-day), "named")
	r.blob("3", "earlier", sweepNow.Add(-2*day))
	r.sweep.Rows = &brokenRows{sweepRows: r.rows}
	rep := r.pass()
	if got := len(r.blobs.keys()); got != 4 || len(r.trail.all()) != 0 || rep.KeysDeleted != 0 || rep.RowsDeleted != 0 || rep.Failed == 0 {
		t.Fatalf("with the database down the sweep deleted: keys %v, trail %v, report %+v", r.blobs.keys(), r.trail.all(), rep)
	}
}

type brokenRows struct{ *sweepRows }

func (brokenRows) SavedSession(context.Context, domain.TaskID) (domain.SavedSession, bool, error) {
	return domain.SavedSession{}, false, errDown
}

func (brokenRows) ExpiredSessions(context.Context, time.Time, int) ([]domain.TaskID, error) {
	return nil, errDown
}

func TestAThousandSavedSessionsTakeTwoListsAThousandLooksAgainAndAThousandDeletes(t *testing.T) {
	r := newSweepRig(t)
	for i := range 1000 {
		id := domain.TaskID(fmt.Sprintf("t%04d", i))
		r.saved(id, sweepNow.Add(-day), "current")
		r.blob(id, "earlier turn", sweepNow.Add(-2*day))
	}
	rep := r.pass()
	deletes := len(r.trail.all())
	if rep.Tasks != 1000 || rep.KeysDeleted != 1000 || rep.More || deletes != 1000 {
		t.Fatalf("report %+v, %d deletes", rep, deletes)
	}
	// Two pages of 1 000 for the 2 000 keys, then one look again at each key before it is deleted.
	if r.blobs.lists != 2+1000 {
		t.Fatalf("%d list calls", r.blobs.lists)
	}
	t.Logf("1000 sessions with 2 keys each: %d list calls, %d deletes", r.blobs.lists, deletes)
	if again := r.pass(); again.KeysDeleted != 0 || r.blobs.lists != 2+1000+1 {
		t.Fatalf("a settled bucket of 1 000 keys costs 1 list and no delete: %+v, %d lists", again, r.blobs.lists)
	}
}

func TestAThousandExpiredRowsTakeTwoPasses(t *testing.T) {
	r := newSweepRig(t)
	for i := range 1000 {
		r.saved(domain.TaskID(fmt.Sprintf("t%04d", i)), sweepNow.Add(-40*day), "only")
	}
	first := r.pass()
	second := r.pass()
	if first.RowsDeleted != 500 || second.RowsDeleted != 500 || len(r.blobs.keys()) != 0 || r.rows.has("t0000") {
		t.Fatalf("%+v then %+v", first, second)
	}
	t.Logf("1000 expired rows: %d list calls, %d row and key deletes over 2 passes", r.blobs.lists, len(r.trail.all()))
}
