package machine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const day = 24 * time.Hour

var sweepNow = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

// logged keeps the records of a log.
type logged struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (l *logged) Enabled(context.Context, slog.Level) bool { return true }
func (l *logged) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *logged) WithGroup(string) slog.Handler            { return l }
func (l *logged) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, r)
	return nil
}

// attrs are the attributes of the records whose message is msg, one map each.
func (l *logged) attrs(msg string) []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, r := range l.recs {
		if r.Message != msg {
			continue
		}
		m := map[string]any{}
		r.Attrs(func(a slog.Attr) bool { m[a.Key] = a.Value.Any(); return true })
		out = append(out, m)
	}
	return out
}

type sweepRig struct {
	t     *testing.T
	clock *fixedClock
	trail *trail
	blobs *agedBlobs
	rows  *sweepRows
	log   *logged
	days  int
	// daysErr, when set, is what reading the days setting says.
	daysErr error
	sweep   *SessionSweep
}

func newSweepRig(t *testing.T) *sweepRig {
	t.Helper()
	tr := &trail{}
	r := &sweepRig{t: t, clock: &fixedClock{at: sweepNow}, trail: tr, blobs: newAgedBlobs(tr), rows: newSweepRows(tr), log: &logged{}}
	r.sweep = r.sweeper()
	return r
}

// sweeper is another process's sweep over the same bucket and table.
func (r *sweepRig) sweeper() *SessionSweep {
	return &SessionSweep{
		Blobs: r.blobs, Rows: r.rows, Clock: r.clock, Log: slog.New(r.log),
		Days: func(context.Context) (int, error) { return r.days, r.daysErr },
	}
}

func sumFor(body string) domain.BlobSum { return sha256.Sum256([]byte(body)) }

func keyFor(task domain.TaskID, body string) string { return domain.SessionBlobKey(task, sumFor(body)) }

// blob puts a session file of task, written at.
func (r *sweepRig) blob(task domain.TaskID, body string, at time.Time) string {
	r.blobs.put(keyFor(task, body), int64(len(body)), at)
	return keyFor(task, body)
}

// saved is a save of task at at: its files uploaded then, its row naming them.
func (r *sweepRig) saved(task domain.TaskID, at time.Time, bodies ...string) {
	s := domain.SavedSession{Task: task, Harness: "claude", Run: 1, SavedAt: at}
	for i, b := range bodies {
		r.blob(task, b, at)
		s.Files = append(s.Files, domain.SessionFile{Path: fmt.Sprintf("f%d", i), Size: int64(len(b)), Sum: sumFor(b)})
	}
	r.rows.save(s)
}

func (r *sweepRig) pass() SweepReport {
	r.t.Helper()
	return r.sweep.Pass(context.Background())
}

func (r *sweepRig) wantKeys(want ...string) {
	r.t.Helper()
	slices.Sort(want)
	if got := r.blobs.keys(); !slices.Equal(got, want) {
		r.t.Fatalf("the bucket holds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestUnnamedKeysGoAndNamedKeysStay(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-day), "turn 1 and 2")
	earlier := r.blob("1", "turn 1", sweepNow.Add(-2*day))
	rep := r.pass()
	r.wantKeys(keyFor("1", "turn 1 and 2"))
	if r.blobs.has(earlier) || rep.KeysDeleted != 1 || rep.BytesDeleted != int64(len("turn 1")) || rep.BytesKept != int64(len("turn 1 and 2")) || rep.Failed != 0 {
		t.Fatalf("report %+v", rep)
	}
	if !r.rows.has("1") {
		t.Fatal("the sweep removed a row that is not due")
	}
}

func TestAYoungKeyStaysEvenWhenNoRowNamesIt(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-day), "current")
	inFlight := r.blob("1", "being saved", sweepNow.Add(-domain.SessionYoung+time.Second))
	r.pass()
	if !r.blobs.has(inFlight) {
		t.Fatal("a key younger than 16 minutes was deleted")
	}
	r.clock.advance(2 * time.Second)
	r.pass()
	if r.blobs.has(inFlight) {
		t.Fatal("a key 16 minutes old that no row names was kept")
	}
}

func TestATaskWithNoRowLosesItsKeysOnlyAfterTheYoungBound(t *testing.T) {
	r := newSweepRig(t)
	a := r.blob("7", "first file", sweepNow.Add(-time.Minute))
	b := r.blob("7", "second file", sweepNow.Add(-time.Hour))
	rep := r.pass()
	r.wantKeys(a)
	if rep.KeysDeleted != 1 || b == "" {
		t.Fatalf("report %+v", rep)
	}
	r.clock.advance(domain.SessionYoung)
	r.pass()
	r.wantKeys()
}

func TestTheDaysSettingDecidesWhenARowExpires(t *testing.T) {
	cases := []struct {
		name    string
		days    int
		ageDays int
		expired bool
	}{
		{"unset keeps 29 days", 0, 29, false},
		{"unset drops 31 days", 0, 31, true},
		{"seven days drops 8", 7, 8, true},
		{"seven days keeps 6", 7, 6, false},
		{"one day drops 2", 1, 2, true},
		{"a negative setting is the default", -3, 20, false},
		{"past the longest, a year", 100000, 300, false},
		{"past the longest, dropped after a year", 100000, 366, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSweepRig(t)
			r.days = c.days
			r.saved("1", sweepNow.Add(-time.Duration(c.ageDays)*day), "session")
			r.pass()
			if got := !r.rows.has("1"); got != c.expired {
				t.Fatalf("row expired = %v, want %v", got, c.expired)
			}
			if got := !r.blobs.has(keyFor("1", "session")); got != c.expired {
				t.Fatalf("bytes gone = %v, want %v", got, c.expired)
			}
		})
	}
}

func TestAnUnreadableDaysSettingDropsNoRowButStillSweepsStrayKeys(t *testing.T) {
	r := newSweepRig(t)
	r.daysErr = errors.New("settings are down")
	r.saved("1", sweepNow.Add(-400*day), "old session")
	stray := r.blob("2", "stray", sweepNow.Add(-day))
	r.pass()
	if !r.rows.has("1") || !r.blobs.has(keyFor("1", "old session")) {
		t.Fatal("an expiry was decided with no days setting")
	}
	if r.blobs.has(stray) {
		t.Fatal("a stray key was kept because the settings could not be read")
	}
}

func TestAnExpiredRowGoesBeforeItsBytesSoNoRowEverNamesMissingBytes(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "a", "b", "c")
	r.blobs.onDelete = func(key string) {
		if r.rows.has("1") {
			t.Errorf("the bytes %s are going while the row that names them stays", key)
		}
	}
	rep := r.pass()
	r.wantKeys()
	events := r.trail.all()
	if len(events) != 4 || events[0] != "row 1" || rep.RowsDeleted != 1 || rep.KeysDeleted != 3 {
		t.Fatalf("order %v, report %+v, want the row first and then its three keys", events, rep)
	}
}

func TestACrashBetweenTheRowAndItsBytesLeavesOnlyBytesTheNextPassTakes(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "a", "b")
	boom := errors.New("the store went away")
	r.blobs.deleteFail = map[string]error{keyFor("1", "a"): boom, keyFor("1", "b"): boom}
	rep := r.pass()
	if r.rows.has("1") || rep.Failed == 0 || rep.KeysDeleted != 0 || rep.BytesKept != 2 {
		t.Fatalf("row kept %v, report %+v", r.rows.has("1"), rep)
	}
	if !r.blobs.has(keyFor("1", "a")) {
		t.Fatal("a delete that failed took the bytes anyway")
	}
	r.blobs.deleteFail = nil
	rep = r.pass()
	r.wantKeys()
	if rep.KeysDeleted != 2 || rep.Failed != 0 {
		t.Fatalf("the next pass: %+v", rep)
	}
}

func TestARowThatCannotBeDeletedKeepsItsBytes(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "a")
	r.saved("2", sweepNow.Add(-40*day), "b")
	r.rows.deleteFail = map[domain.TaskID]error{"1": errors.New("database is down")}
	rep := r.pass()
	if !r.rows.has("1") || !r.blobs.has(keyFor("1", "a")) {
		t.Fatal("the bytes of a row that could not be deleted went")
	}
	if r.rows.has("2") || r.blobs.has(keyFor("2", "b")) || rep.Failed != 1 {
		t.Fatalf("task 2 should be swept whole: report %+v", rep)
	}
}

func TestARowReplacedByASaveDuringTheSweepKeepsItsBytes(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "old")
	r.sweep.Rows = &racedRows{sweepRows: r.rows, beforeDelete: func() {
		r.blob("1", "fresh", sweepNow)
		r.rows.save(domain.SavedSession{Task: "1", SavedAt: sweepNow, Files: []domain.SessionFile{{Path: "a", Sum: sumFor("old")}, {Path: "b", Sum: sumFor("fresh")}}})
	}}
	r.pass()
	r.wantKeys(keyFor("1", "old"), keyFor("1", "fresh"))
	if !r.rows.has("1") {
		t.Fatal("the new save's row went")
	}
}

type racedRows struct {
	*sweepRows
	beforeDelete func()
}

func (r *racedRows) DeleteExpiredSession(ctx context.Context, id domain.TaskID, before time.Time) (bool, error) {
	r.beforeDelete()
	return r.sweepRows.DeleteExpiredSession(ctx, id, before)
}

func TestARowWithNoBytesStillExpires(t *testing.T) {
	r := newSweepRig(t)
	r.rows.save(domain.SavedSession{Task: "1", SavedAt: sweepNow.Add(-40 * day)})
	rep := r.pass()
	if r.rows.has("1") || rep.RowsDeleted != 1 {
		t.Fatalf("row kept: %+v", rep)
	}
}

func TestTheSweepReadsOnlySessionKeysAndLeavesResultsAlone(t *testing.T) {
	r := newSweepRig(t)
	page := domain.ResultBlobKey("1", sumFor("page"))
	r.blobs.put(page, 4, sweepNow.Add(-400*day))
	odd := "sessions/1/not-a-sum"
	r.blobs.put(odd, 3, sweepNow.Add(-400*day))
	r.blobs.put("sessions-other/1/"+sumFor("x").String(), 1, sweepNow.Add(-400*day))
	r.saved("1", sweepNow.Add(-40*day), "gone")
	r.pass()
	r.pass()
	if !r.blobs.has(page) || !r.blobs.has(odd) || !r.blobs.has("sessions-other/1/"+sumFor("x").String()) {
		t.Fatalf("the sweep deleted what is no session file: %v", r.blobs.keys())
	}
	for _, p := range r.blobs.prefixes {
		if !strings.HasPrefix(p, "sessions/") {
			t.Errorf("the sweep listed %q", p)
		}
	}
	for _, e := range r.trail.all() {
		if k, ok := strings.CutPrefix(e, "blob "); ok && !strings.HasPrefix(k, "sessions/") {
			t.Errorf("the sweep deleted %q", k)
		}
	}
}

func TestOnePassLogsOneLineOfWhatItSawDeletedAndKept(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-day), "keep me")
	r.blob("1", "earlier", sweepNow.Add(-2*day))
	r.saved("2", sweepNow.Add(-40*day), "expired one", "expired two")
	r.blob("3", "stray", sweepNow.Add(-day))
	r.pass()
	lines := r.log.attrs("session sweep")
	if len(lines) != 1 {
		t.Fatalf("%d session sweep lines, want one", len(lines))
	}
	want := map[string]any{
		"tasks": int64(3), "keys_deleted": int64(4), "bytes_deleted": int64(len("earlier") + len("expired one") + len("expired two") + len("stray")),
		"bytes_kept": int64(len("keep me")), "rows_deleted": int64(1), "failed": int64(0), "days": int64(30), "complete": true,
	}
	for k, v := range want {
		if lines[0][k] != v {
			t.Errorf("%s = %v (%T), want %v", k, lines[0][k], lines[0][k], v)
		}
	}
}

func TestAListFailureLeavesThePassToResumeAndKeepsEverythingNamed(t *testing.T) {
	r := newSweepRig(t)
	r.sweep.Page = 2
	for i := range 6 {
		r.blob(domain.TaskID(fmt.Sprintf("%d", 10+i)), "stray", sweepNow.Add(-day))
	}
	r.saved("9", sweepNow.Add(-day), "named")
	// The first list call is the walk's first page; the second, the next page, fails.
	r.blobs.listFail = map[int]error{2: errors.New("the bucket did not answer")}
	rep := r.pass()
	if rep.Failed != 1 || !rep.More {
		t.Fatalf("report %+v, want one failure and more to do", rep)
	}
	if !r.blobs.has(keyFor("9", "named")) {
		t.Fatal("a named key went")
	}
	for range 5 {
		r.pass()
	}
	r.wantKeys(keyFor("9", "named"))
}

func TestADeleteFailureKeepsThatKeyAndTheOthersGo(t *testing.T) {
	r := newSweepRig(t)
	a, b := r.blob("1", "a", sweepNow.Add(-day)), r.blob("2", "b", sweepNow.Add(-day))
	r.blobs.deleteFail = map[string]error{a: errors.New("refused")}
	rep := r.pass()
	if !r.blobs.has(a) || r.blobs.has(b) || rep.Failed != 1 || rep.KeysDeleted != 1 {
		t.Fatalf("report %+v, keys %v", rep, r.blobs.keys())
	}
	r.blobs.deleteFail = nil
	r.pass()
	r.wantKeys()
}

func TestAPassIsBoundedAndTheNextOneContinuesWhereItStopped(t *testing.T) {
	r := newSweepRig(t)
	r.sweep.KeysPerPass, r.sweep.Page = 10, 4
	var named []string
	for i := range 12 {
		id := domain.TaskID(fmt.Sprintf("%02d", i))
		r.saved(id, sweepNow.Add(-day), "kept")
		named = append(named, keyFor(id, "kept"))
	}
	for i := range 25 {
		r.blob(domain.TaskID(fmt.Sprintf("%02d", 50+i)), "stray", sweepNow.Add(-day))
	}
	first := r.pass()
	if first.KeysDeleted != 0 || !first.More || len(r.blobs.keys()) != 37 {
		t.Fatalf("first pass %+v: the keys it walks are all named, so it deletes none and says more follow", first)
	}
	for range 6 {
		r.pass()
	}
	r.wantKeys(named...)
	if last := r.pass(); last.KeysDeleted != 0 || last.BytesKept != int64(12*len("kept")) {
		t.Fatalf("a settled bucket: %+v", last)
	}
}

func TestAnUnreadableRowKeepsEveryKeyOfItsTaskAndTheOthersAreSwept(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-day), "named")
	earlier := r.blob("1", "earlier", sweepNow.Add(-2*day))
	stray := r.blob("2", "stray", sweepNow.Add(-day))
	r.rows.readFail = map[domain.TaskID]error{"1": errors.New("database is down")}
	rep := r.pass()
	if !r.blobs.has(keyFor("1", "named")) || !r.blobs.has(earlier) || r.blobs.has(stray) || rep.Failed != 1 {
		t.Fatalf("keys %v, report %+v", r.blobs.keys(), rep)
	}
}

func TestTwoSweepersOverOneBucketDoNotErrorAndDeleteEachRowOnce(t *testing.T) {
	r := newSweepRig(t)
	for i := range 8 {
		id := domain.TaskID(fmt.Sprintf("%d", i))
		r.saved(id, sweepNow.Add(-40*day), "x"+string(id), "y"+string(id))
		r.blob(id, "stray"+string(id), sweepNow.Add(-day))
	}
	r.saved("keep", sweepNow.Add(-day), "kept")
	r.blob("keep", "earlier", sweepNow.Add(-2*day))
	var wg sync.WaitGroup
	reports := make([]SweepReport, 2)
	for i := range reports {
		s := r.sweeper()
		wg.Go(func() { reports[i] = s.Pass(context.Background()) })
	}
	wg.Wait()
	r.wantKeys(keyFor("keep", "kept"))
	for i, rep := range reports {
		if rep.Failed != 0 {
			t.Errorf("sweeper %d failed %d times", i, rep.Failed)
		}
	}
	if got := reports[0].RowsDeleted + reports[1].RowsDeleted; got != 8 {
		t.Errorf("rows deleted %d times between them, want 8", got)
	}
	for id, n := range r.rows.wonBy {
		if n != 1 {
			t.Errorf("row %s deleted %d times", id, n)
		}
	}
}

func TestAPassOfAStoppingPortalLogsNothingAndDeletesNothing(t *testing.T) {
	r := newSweepRig(t)
	r.saved("1", sweepNow.Add(-40*day), "a")
	r.blob("2", "stray", sweepNow.Add(-day))
	ctx, stop := context.WithCancel(context.Background())
	stop()
	r.sweep.Blobs, r.sweep.Rows = ctxBlobs{r.blobs}, ctxRows{r.rows}
	rep := r.sweep.Pass(ctx)
	if rep.Failed != 0 || len(r.log.attrs("session sweep")) != 0 || len(r.log.attrs("session sweep: list the session keys")) != 0 {
		t.Fatalf("report %+v, logged %d records", rep, len(r.log.recs))
	}
	if len(r.blobs.keys()) != 2 || !r.rows.has("1") {
		t.Fatal("a stopped pass deleted something")
	}
}

type ctxBlobs struct{ *agedBlobs }

func (b ctxBlobs) List(ctx context.Context, p, a string, n int) (domain.BlobPage, error) {
	if err := ctx.Err(); err != nil {
		return domain.BlobPage{}, fmt.Errorf("stopped: %w", err)
	}
	return b.agedBlobs.List(ctx, p, a, n)
}

func (b ctxBlobs) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("stopped: %w", err)
	}
	return b.agedBlobs.Delete(ctx, key)
}

type ctxRows struct{ *sweepRows }

func (r ctxRows) ExpiredSessions(ctx context.Context, before time.Time, limit int) ([]domain.TaskID, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("stopped: %w", err)
	}
	return r.sweepRows.ExpiredSessions(ctx, before, limit)
}
