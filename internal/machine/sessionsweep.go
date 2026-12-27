package machine

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// SessionRows is the table of saved sessions, as the sweep reads and removes from it.
type SessionRows interface {
	SavedSession(ctx context.Context, id domain.TaskID) (domain.SavedSession, bool, error)
	// ExpiredSessions names the tasks whose session was saved before the given time, oldest first, at most limit.
	ExpiredSessions(ctx context.Context, before time.Time, limit int) ([]domain.TaskID, error)
	// DeleteExpiredSession removes the row when it was saved before the given time, and says whether this call did.
	DeleteExpiredSession(ctx context.Context, id domain.TaskID, before time.Time) (bool, error)
}

// Bounds of one pass of the sweep, so a first pass over a large bucket ends in minutes and the next one goes on.
const (
	// sweepKeysPerPass is how many keys one pass walks, besides the keys of the rows it expires.
	sweepKeysPerPass = 5000
	// sweepExpiredPerPass is how many expired rows one pass takes.
	sweepExpiredPerPass = 500
)

// SessionSweep takes from the blob store what saved sessions leave behind, and the rows that have expired. Every
// portal replica runs one: a pass changes nothing a pass of another replica has changed, so two of them meet at most
// in a delete of a key that is already gone.
//
// Two things go. The bytes of an expired row: the row is deleted first, by one statement that also checks its age,
// so a save that replaced it since keeps it, and only the call that deleted it removes its bytes. And every key
// under sessions/ that is old enough and that no row names, a task with no row naming none. A crash after the row
// and before its bytes leaves keys no row names, which the next walk takes; the other order would leave a row naming
// bytes that are gone. A key younger than domain.SessionStrayAge is never touched: a save uploads before it writes its row.
type SessionSweep struct {
	Blobs domain.BlobStore
	Rows  SessionRows
	// Days is how many days a session is kept after its last save, as the settings say, zero for the default. When it
	// cannot be read the pass expires no row.
	Days  func(ctx context.Context) (int, error)
	Clock Clock
	Log   *slog.Logger
	// KeysPerPass and Page, when set, replace the bounds of a pass and the size of a listing.
	KeysPerPass, Page int

	after string
}

// SweepReport is what one pass did. More is true when keys or expired rows remain past the pass's bounds, for a pass soon after.
type SweepReport struct {
	Tasks, KeysDeleted, RowsDeleted, Failed int
	BytesDeleted, BytesKept                 int64
	More                                    bool
}

type sweepRun struct {
	SweepReport
	seen map[domain.TaskID]bool
}

func (r *sweepRun) task(id domain.TaskID) {
	if !r.seen[id] {
		r.seen[id] = true
		r.Tasks++
	}
}

// Pass sweeps once and logs one line of what it saw, deleted and kept. A failure is counted in the line and its cause
// logged; the pass goes on with what it can, and a key it could not delete is met again by the next walk.
func (s *SessionSweep) Pass(ctx context.Context) SweepReport {
	run := &sweepRun{seen: map[domain.TaskID]bool{}}
	now := s.Clock.Now().UTC()
	days, err := s.Days(ctx)
	if err != nil {
		s.fail(ctx, run, "read the days sessions are kept", err)
	} else {
		s.expire(ctx, run, now, domain.SessionKeep(days))
	}
	s.walk(ctx, run, now)
	if ctx.Err() != nil {
		return run.SweepReport
	}
	s.Log.Info("session sweep", "tasks", run.Tasks, "keys_deleted", run.KeysDeleted, "bytes_deleted", run.BytesDeleted,
		"bytes_kept", run.BytesKept, "rows_deleted", run.RowsDeleted, "failed", run.Failed, "days", int(domain.SessionKeep(days)/(24*time.Hour)), "complete", !run.More)
	return run.SweepReport
}

func (s *SessionSweep) fail(ctx context.Context, run *sweepRun, what string, err error) {
	if ctx.Err() != nil {
		return
	}
	run.Failed++
	s.Log.Warn("session sweep: "+what, "err", err)
}

// expire deletes the rows saved more than keep ago, each before its bytes.
func (s *SessionSweep) expire(ctx context.Context, run *sweepRun, now time.Time, keep time.Duration) {
	cutoff := now.Add(-keep)
	ids, err := s.Rows.ExpiredSessions(ctx, cutoff, sweepExpiredPerPass)
	if err != nil {
		s.fail(ctx, run, "list the expired rows", err)
		return
	}
	run.More = len(ids) >= sweepExpiredPerPass
	for _, id := range ids {
		if !domain.SessionTaskOK(id) {
			s.fail(ctx, run, "skip the row of a task id no session key can hold", fmt.Errorf("task id %q", id))
			continue
		}
		run.task(id)
		gone, err := s.Rows.DeleteExpiredSession(ctx, id, cutoff)
		if err != nil {
			s.fail(ctx, run, "delete the row of "+string(id), err)
			continue
		}
		if gone {
			run.RowsDeleted++
			s.dropTask(ctx, run, id, now)
		}
	}
}

// dropTask deletes the old keys of a task whose row is gone.
func (s *SessionSweep) dropTask(ctx context.Context, run *sweepRun, id domain.TaskID, now time.Time) {
	for after := ""; ; {
		page, err := s.Blobs.List(ctx, domain.SessionBlobPrefix(id), after, s.page())
		if err != nil {
			s.fail(ctx, run, "list the keys of "+string(id), err)
			return
		}
		del, _ := domain.SessionGarbage(page.Entries, nil, now)
		_ = s.drop(ctx, run, del, now)
		if !page.More || len(page.Entries) == 0 {
			return
		}
		after = page.Entries[len(page.Entries)-1].Key
	}
}

func (s *SessionSweep) page() int {
	if s.Page > 0 {
		return s.Page
	}
	return domain.MaxBlobPage
}

// walk lists the keys under sessions/ from where the last pass stopped, up to the pass's bound, and deletes those old
// ones no row names.
func (s *SessionSweep) walk(ctx context.Context, run *sweepRun, now time.Time) {
	listed, more, err := s.list(ctx)
	if err != nil {
		s.fail(ctx, run, "list the session keys", err)
		more = true
	}
	for _, id := range domain.SessionTasks(listed) {
		run.task(id)
	}
	rows, listed := s.rowsOf(ctx, run, listed)
	del, kept := domain.SessionGarbage(listed, rows, now)
	run.BytesKept += kept + s.drop(ctx, run, del, now)
	run.More = run.More || more
	if len(listed) > 0 && more {
		s.after = listed[len(listed)-1].Key
	} else if err == nil {
		s.after = ""
	}
}

// list gathers pages from the cursor until the pass's bound or the end. A page that fails ends the gathering, with
// the keys before it.
func (s *SessionSweep) list(ctx context.Context) (listed []domain.BlobEntry, more bool, err error) {
	bound := s.KeysPerPass
	if bound <= 0 {
		bound = sweepKeysPerPass
	}
	after := s.after
	for len(listed) < bound {
		page, err := s.Blobs.List(ctx, domain.SessionBlobPrefix(""), after, s.page())
		if err != nil {
			return listed, true, fmt.Errorf("after %q: %w", after, err)
		}
		listed = append(listed, page.Entries...)
		if !page.More || len(page.Entries) == 0 {
			return listed, false, nil
		}
		after = page.Entries[len(page.Entries)-1].Key
	}
	return listed, true, nil
}

// rowsOf reads the row of each task the keys belong to, now. A task whose row cannot be read is left out of the keys
// it comes back with, so a key of it is never taken for a key of a task with no row.
func (s *SessionSweep) rowsOf(ctx context.Context, run *sweepRun, listed []domain.BlobEntry) (map[domain.TaskID]domain.SavedSession, []domain.BlobEntry) {
	rows := map[domain.TaskID]domain.SavedSession{}
	unread := map[domain.TaskID]bool{}
	for _, id := range domain.SessionTasks(listed) {
		row, found, err := s.Rows.SavedSession(ctx, id)
		switch {
		case err != nil:
			s.fail(ctx, run, "read the row of "+string(id), err)
			unread[id] = true
		case found:
			rows[id] = row
		}
	}
	if len(unread) == 0 {
		return rows, listed
	}
	var readable []domain.BlobEntry
	for _, e := range listed {
		if id, _, ok := domain.ParseSessionBlobKey(e.Key); ok && unread[id] {
			run.BytesKept += e.Size
			continue
		}
		readable = append(readable, e)
	}
	return rows, readable
}

// stale says whether key is still as old as the sweep listed it. Keys are named by content, so a save that shares a key
// with an earlier one writes it again, which makes it young; the listing may be minutes behind that write.
func (s *SessionSweep) stale(ctx context.Context, key string, now time.Time) (bool, error) {
	page, err := s.Blobs.List(ctx, key, "", 1)
	if err != nil {
		return false, fmt.Errorf("list %s: %w", key, err)
	}
	if len(page.Entries) == 0 || page.Entries[0].Key != key {
		return false, nil
	}
	del, _ := domain.SessionGarbage(page.Entries[:1], nil, now)
	return len(del) == 1, nil
}

// drop deletes the keys that are still old, counting each that goes and each that does not, and gives the bytes of those
// that stay. A key it cannot look at again stays.
func (s *SessionSweep) drop(ctx context.Context, run *sweepRun, del []domain.BlobEntry, now time.Time) (stayed int64) {
	for _, e := range del {
		old, err := s.stale(ctx, e.Key, now)
		if err != nil {
			s.fail(ctx, run, "look again at "+e.Key, err)
			stayed += e.Size
			continue
		}
		if !old {
			stayed += e.Size
			continue
		}
		if err := s.Blobs.Delete(ctx, e.Key); err != nil {
			s.fail(ctx, run, "delete "+e.Key, err)
			stayed += e.Size
			continue
		}
		run.KeysDeleted++
		run.BytesDeleted += e.Size
	}
	return stayed
}
