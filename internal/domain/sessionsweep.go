package domain

import (
	"strings"
	"time"
)

// The days a saved session is kept after its last save: DefaultSessionDays when the settings name none, and never
// more than MaxSessionDays. One day is the least, so there is no setting that keeps nothing: a portal with no blob
// store saves no session at all.
const (
	DefaultSessionDays = 30
	MaxSessionDays     = 365
)

// SessionStrayAge is how old a key no row names must be before the sweep deletes it, longer than any save and its
// retries. A session only grows, so a save never writes bytes equal to a file superseded a day ago; a re-written key
// has a fresh LastModified.
const SessionStrayAge = 24 * time.Hour

// SessionKeep is how long a session is kept after its last save when the settings name days: the default for zero or
// less, the longest for more than MaxSessionDays.
func SessionKeep(days int) time.Duration {
	switch {
	case days <= 0:
		days = DefaultSessionDays
	case days > MaxSessionDays:
		days = MaxSessionDays
	}
	return time.Duration(days) * 24 * time.Hour
}

// SessionKeep is how long the settings keep a saved session after its last save.
func (s Settings) SessionKeep() time.Duration { return SessionKeep(s.SessionDays) }

// SessionBlobPrefix is the start of the keys of task's saved sessions, and of every task's when task is empty. It ends
// at a slash, so one task's prefix never holds another's keys, and it never reaches a result's.
func SessionBlobPrefix(task TaskID) string {
	if task == "" {
		return "sessions/"
	}
	return "sessions/" + string(task) + "/"
}

// SessionTaskOK says whether task's keys are session keys, as ParseSessionBlobKey reads them back.
func SessionTaskOK(task TaskID) bool {
	got, _, ok := ParseSessionBlobKey(SessionBlobKey(task, BlobSum{}))
	return ok && got == task
}

// ParseSessionBlobKey reads a key SessionBlobKey made, false for any other key.
func ParseSessionBlobKey(key string) (TaskID, BlobSum, bool) {
	rest, ok := strings.CutPrefix(key, SessionBlobPrefix(""))
	task, leaf, cut := strings.Cut(rest, "/")
	if !ok || !cut || task == "" || task == "." || task == ".." || strings.Contains(leaf, "/") {
		return "", BlobSum{}, false
	}
	var sum BlobSum
	if sum.UnmarshalText([]byte(leaf)) != nil || sum.String() != leaf {
		return "", BlobSum{}, false
	}
	return TaskID(task), sum, true
}

// BlobEntry is a blob a listing names: its key under the store's prefix, its size and when it was last written. A zero
// Modified is a store that did not say.
type BlobEntry struct {
	Key      string
	Size     int64
	Modified time.Time
}

// SessionGarbage splits listed keys into those the sweep deletes and the bytes it keeps. A key is deleted when it is a
// session key, at least SessionStrayAge old at now, and its task's record, in rows when the task has one, does not name it.
// A key that is no session key, or has no known age, is kept, and a key listed twice is deleted once.
func SessionGarbage(listed []BlobEntry, rows map[TaskID]SavedSession, now time.Time) (del []BlobEntry, kept int64) {
	gone := map[string]bool{}
	for _, e := range listed {
		task, sum, ok := ParseSessionBlobKey(e.Key)
		switch {
		case !ok || e.Modified.IsZero() || now.Sub(e.Modified) < SessionStrayAge || namedBy(rows[task], sum):
			kept += e.Size
		case !gone[e.Key]:
			gone[e.Key] = true
			del = append(del, e)
		}
	}
	return del, kept
}

func namedBy(row SavedSession, sum BlobSum) bool {
	for _, f := range row.Files {
		if f.Sum == sum {
			return true
		}
	}
	return false
}

// SessionTasks are the tasks the session keys among listed belong to, each once, in the order they first appear.
func SessionTasks(listed []BlobEntry) []TaskID {
	var out []TaskID
	seen := map[TaskID]bool{}
	for _, e := range listed {
		if task, _, ok := ParseSessionBlobKey(e.Key); ok && !seen[task] {
			seen[task] = true
			out = append(out, task)
		}
	}
	return out
}
