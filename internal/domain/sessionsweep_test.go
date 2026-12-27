package domain_test

import (
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func sumOf(s string) domain.BlobSum { return sha256.Sum256([]byte(s)) }

const day = 24 * time.Hour

func TestSessionDaysDefaultToThirtyAndStayWithinOneToAYear(t *testing.T) {
	for _, c := range []struct {
		days int
		want time.Duration
	}{{0, 30 * day}, {1, day}, {7, 7 * day}, {365, 365 * day}, {-5, 30 * day}, {366, 365 * day}, {100000, 365 * day}} {
		if got := domain.SessionKeep(c.days); got != c.want {
			t.Errorf("SessionKeep(%d) = %v, want %v", c.days, got, c.want)
		}
	}
	if got := (domain.Settings{}).SessionKeep(); got != 30*day {
		t.Errorf("settings with no session_days keep %v, want 30 days", got)
	}
}

func TestSessionDaysOfZeroToAYearAreValidAndNothingElse(t *testing.T) {
	for _, days := range []int{0, 1, 30, 365} {
		if err := (domain.Settings{SessionDays: days}).Validate(); err != nil {
			t.Errorf("session_days %d refused: %v", days, err)
		}
	}
	for _, days := range []int{-1, 366} {
		err := (domain.Settings{SessionDays: days}).Validate()
		if err == nil || !strings.Contains(err.Error(), "session_days") || !strings.Contains(err.Error(), "leave it out, or write 0, for 30") {
			t.Errorf("session_days %d: %v, want a refusal naming session_days that says 0 means 30", days, err)
		}
	}
}

func TestSessionBlobKeyReadsBackAndNothingElseIsASessionKey(t *testing.T) {
	sum := sumOf("a")
	task, got, ok := domain.ParseSessionBlobKey(domain.SessionBlobKey("42", sum))
	if !ok || task != "42" || got != sum {
		t.Fatalf("a session key reads %q %v %v", task, got, ok)
	}
	for _, key := range []string{
		"results/42/" + sum.String(),
		"sessions/42",
		"sessions/42/",
		"sessions//" + sum.String(),
		"sessions/42/notasum",
		"sessions/42/" + strings.ToUpper(sum.String()),
		"sessions/42/extra/" + sum.String(),
		"sessions/../" + sum.String(),
		"sessions/./" + sum.String(),
		"sessions/../results/x",
		"sessions-old/42/" + sum.String(),
		"x/sessions/42/" + sum.String(),
		"",
	} {
		if task, _, ok := domain.ParseSessionBlobKey(key); ok {
			t.Errorf("%q reads as a session key of task %q", key, task)
		}
	}
}

func TestTheSweepPrefixesReachSessionKeysAndNeverResults(t *testing.T) {
	sum := sumOf("a")
	if p := domain.SessionBlobPrefix(""); !strings.HasPrefix(domain.SessionBlobKey("1", sum), p) || strings.HasPrefix(domain.ResultBlobKey("1", sum), p) {
		t.Errorf("the all-tasks prefix %q must hold session keys and no result key", p)
	}
	if p := domain.SessionBlobPrefix("1"); !strings.HasPrefix(domain.SessionBlobKey("1", sum), p) || strings.HasPrefix(domain.SessionBlobKey("10", sum), p) {
		t.Errorf("task 1's prefix %q must end at the slash, so it never holds task 10's keys", p)
	}
}

func TestSessionGarbageIsTheOldKeysNoRowNames(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	old := now.Add(-25 * time.Hour)
	entry := func(task domain.TaskID, body string, at time.Time) domain.BlobEntry {
		return domain.BlobEntry{Key: domain.SessionBlobKey(task, sumOf(body)), Size: int64(len(body)), Modified: at}
	}
	named := domain.SavedSession{Task: "1", Files: []domain.SessionFile{{Path: "a", Size: 1, Sum: sumOf("kept")}}}
	rows := map[domain.TaskID]domain.SavedSession{"1": named}
	entries := []domain.BlobEntry{
		entry("1", "kept", old),
		entry("1", "earlier save", old),
		entry("1", "in flight", now.Add(-domain.SessionStrayAge+time.Second)),
		entry("1", "just old enough", now.Add(-domain.SessionStrayAge)),
		entry("2", "no row", old),
		entry("2", "no row, in flight", now.Add(-time.Minute)),
		entry("3", "unknown time", time.Time{}),
		{Key: "sessions/1/not-a-sum", Size: 7, Modified: old},
		{Key: domain.ResultBlobKey("1", sumOf("page")), Size: 9, Modified: old},
	}
	del, kept := domain.SessionGarbage(entries, rows, now)
	want := map[string]bool{
		entries[1].Key: true, entries[3].Key: true, entries[4].Key: true,
	}
	for _, e := range del {
		if !want[e.Key] {
			t.Errorf("deletes %s", e.Key)
		}
		delete(want, e.Key)
	}
	for k := range want {
		t.Errorf("keeps %s, which nothing names", k)
	}
	var wantKept int64
	for _, i := range []int{0, 2, 5, 6, 7, 8} {
		wantKept += entries[i].Size
	}
	if kept != wantKept {
		t.Errorf("kept %d bytes, want %d", kept, wantKept)
	}
}

func TestSessionGarbageNeverNamesTheSameKeyTwice(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	e := domain.BlobEntry{Key: domain.SessionBlobKey("1", sumOf("x")), Size: 1, Modified: now.Add(-2 * day)}
	del, _ := domain.SessionGarbage([]domain.BlobEntry{e, e}, nil, now)
	if len(del) != 1 {
		t.Errorf("a key listed twice is deleted %d times in the plan", len(del))
	}
}
