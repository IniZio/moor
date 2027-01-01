package store

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func mustWatches(t *testing.T, s *Store) map[domain.Person]domain.Watches {
	t.Helper()
	got, err := s.Watches(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAWatchIsKeptUntilStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	scope := domain.SpecScope("pr-evidence")
	for range 2 {
		if err := s.SetWatch(ctx, "Mia", scope, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := mustWatches(t, s); !got["Mia"][scope] {
		t.Fatalf("watches %v, want Mia on %s", got, scope)
	}
	if err := s.SetWatch(ctx, "Mia", scope, false); err != nil {
		t.Fatal(err)
	}
	if got := mustWatches(t, s); len(got) != 0 {
		t.Fatalf("watches %v, want none after stopping", got)
	}
}

func TestEveryWatcherOfAScopeIsReadAndStoppingOneLeavesTheOthers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	scope := domain.RepoScope(domain.Repo{Host: "github.com", Path: "example-org/shop-web"})
	for _, p := range []domain.Person{"Mia", "Ken"} {
		if err := s.SetWatch(ctx, p, scope, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetWatch(ctx, "Ana", domain.SpecScope("pr-evidence"), true); err != nil {
		t.Fatal(err)
	}
	got := mustWatches(t, s)
	if !got["Mia"][scope] || !got["Ken"][scope] || got["Ana"][scope] {
		t.Fatalf("watches %v, want Mia and Ken on %s and Ana not", got, scope)
	}
	if err := s.SetWatch(ctx, "Mia", scope, false); err != nil {
		t.Fatal(err)
	}
	if got := mustWatches(t, s); got["Mia"][scope] || !got["Ken"][scope] {
		t.Fatalf("watches %v, want only Ken on %s", got, scope)
	}
}

func TestAnIgnoreAnOlderPortalStoredWatchesNothing(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	if err := s.SetWatch(context.Background(), "Mia", domain.SpecScope("pr-evidence"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(context.Background(), "UPDATE notify_levels SET level = 'ignore'"); err != nil {
		t.Fatal(err)
	}
	if got := mustWatches(t, s); len(got) != 0 {
		t.Fatalf("watches %v, want none for a stored ignore", got)
	}
}

func TestEachNewAskAndEndedTaskIsClaimedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	task := mustCreate(t, s, newTask("t1", "r1"))
	if n, err := s.ClaimNotices(ctx); err != nil || len(n) != 0 {
		t.Fatalf("claimed %v, %v before anything happened", n, err)
	}
	if _, err := s.AddAsk(ctx, domain.Ask{Task: task.ID, Key: "k1", Kind: domain.AskQuestion, Text: "Which?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, "UPDATE tasks SET state = 'done' WHERE id = $1", string(task.ID)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ClaimNotices(ctx); err != nil || len(n) != 2 || n[0].Ask == nil || n[1].Task != task.ID {
		t.Fatalf("claimed %+v, %v, want the ask and the ended task", n, err)
	}
	if n, err := s.ClaimNotices(ctx); err != nil || len(n) != 0 {
		t.Fatalf("claimed %+v, %v again", n, err)
	}
}

func endTask(t *testing.T, s *Store, id, by string, age time.Duration) {
	t.Helper()
	if _, err := s.db.Exec(context.Background(), "UPDATE tasks SET state = 'done', started_by = $2, ended_at = $3 WHERE id = $1", id, by, time.Now().Add(-age)); err != nil {
		t.Fatal(err)
	}
}

func TestTheInboxReadsOpenAsksRecentDecisionsAndTheEndedTasksOfThePerson(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	since := time.Now().Add(-30 * 24 * time.Hour)
	for _, id := range []string{"t1", "t2", "t3", "t4", "t5"} {
		mustCreate(t, s, newTask(id, domain.Revision(id)))
	}
	endTask(t, s, "t2", "Mia", time.Hour)
	endTask(t, s, "t3", "Mia", 40*24*time.Hour)
	endTask(t, s, "t4", domain.EventStarterPrefix+"github", time.Hour)
	endTask(t, s, "t5", "Ken", time.Hour)
	open, err := s.AddAsk(ctx, domain.Ask{Task: "t1", Key: "k1", Kind: domain.AskQuestion, Text: "Which?"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.AddAsk(ctx, domain.Ask{Task: "t5", Key: "k2", Kind: domain.AskQuestion, Text: "Old?"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, "UPDATE asks SET answer = 'x', answered_by = 'Ken', answered_at = $2 WHERE id = $1", old.ID, since.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	read, err := s.InboxOf(ctx, "Mia", since)
	if err != nil {
		t.Fatal(err)
	}
	asks := read.Asks
	var ids []domain.TaskID
	for _, tk := range read.Tasks {
		ids = append(ids, tk.ID)
	}
	if !slices.Equal(ids, []domain.TaskID{"t1", "t2", "t4"}) {
		t.Fatalf("tasks %v, want t1 (an open ask), t2 (Mia's) and t4 (an event's, whose pull request Mia may have written), not t3 (too old) or t5 (Ken's)", ids)
	}
	if len(asks) != 1 || asks[0].ID != open.ID {
		t.Fatalf("asks %+v, want the open one and not the one answered before the window", asks)
	}
}

func TestASupersededAskStaysOutOfTheOpenAsks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "t1"))
	if _, err := s.AddAsk(ctx, domain.Ask{Task: "t1", Key: "k1", Kind: domain.AskQuestion, Text: "Which?"}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.SupersedeAsks(ctx, "t1"); err != nil || n != 1 {
		t.Fatalf("superseded %d asks (%v), want 1", n, err)
	}
	open, err := s.AddAsk(ctx, domain.Ask{Task: "t1", Key: "k2", Kind: domain.AskQuestion, Text: "Again?"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.OpenAsks(ctx, []domain.TaskID{"t1"})
	if err != nil || len(got) != 1 || got[0].ID != open.ID {
		t.Fatalf("open asks %+v (%v), want only the one asked after the supersede", got, err)
	}
}

func seenOf(t *testing.T, s *Store, p domain.Person) map[domain.TaskID]time.Time {
	t.Helper()
	got, err := s.Seen(context.Background(), p, []domain.TaskID{"t1", "t2", "t3"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// seenLongAgo makes t1, t2 and t3, with Mia having opened t1 and Ken t2 two days ago, and returns that time.
func seenLongAgo(t *testing.T, s *Store) time.Time {
	t.Helper()
	for _, id := range []string{"t1", "t2", "t3"} {
		mustCreate(t, s, newTask(id, domain.Revision(id)))
	}
	long := time.Now().Add(-48 * time.Hour).Truncate(time.Microsecond)
	if _, err := s.db.Exec(context.Background(), "INSERT INTO task_seen (person, task_id, seen_at) VALUES ('Mia', 't1', $1), ('Ken', 't2', $1)", long); err != nil {
		t.Fatal(err)
	}
	return long
}

func TestMarkingManyTasksSeenIsOnePersonsAndRestoringPutsBackWhatWasThere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	long := seenLongAgo(t, s)
	was, err := s.MarkAllSeen(ctx, "Mia", []domain.TaskID{"t1", "t2", "t2"})
	if err != nil || len(was) != 2 || !was["t1"].Equal(long) || !was["t2"].IsZero() {
		t.Fatalf("was %v, %v, want t1 at %v and t2 not seen before", was, err, long)
	}
	now := seenOf(t, s, "Mia")
	if len(now) != 2 || !now["t1"].After(long) || now["t2"].IsZero() {
		t.Fatalf("Mia saw %v, want t1 and t2 now and not t3", now)
	}
	if err := s.RestoreSeen(ctx, "Mia", was); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[domain.Person]domain.TaskID{"Mia": "t1", "Ken": "t2"} {
		if got := seenOf(t, s, p); len(got) != 1 || !got[want].Equal(long) {
			t.Fatalf("%s saw %v after the restore, want only %s at %v", p, got, want, long)
		}
	}
}

func recordHit(t *testing.T, s *Store, task, host string, at time.Time) {
	t.Helper()
	h := domain.BlockedHit{Task: domain.TaskID(task), Proxy: domain.BoxProxy, Host: host, Port: 443, Method: "GET", Path: "/", Entry: "GET /", Reason: domain.DenyHost, At: at}
	if err := s.RecordBlocked(context.Background(), h); err != nil {
		t.Fatal(err)
	}
}

func TestTheInboxReadsTheOpenBlockedRequestsAndTheirTasks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	since := time.Now().Add(-30 * 24 * time.Hour)
	for _, id := range []string{"t1", "t2", "t3"} {
		mustCreate(t, s, newTask(id, domain.Revision(id)))
	}
	recordHit(t, s, "t1", "open.example", time.Now())
	recordHit(t, s, "t2", "decided.example", time.Now())
	recordHit(t, s, "t3", "old.example", since.Add(-time.Hour))
	decided, err := s.BlockedRequests(ctx, "t2")
	if err != nil || len(decided) != 1 {
		t.Fatalf("t2 holds %v, %v", decided, err)
	}
	if err := s.DecideBlocked(ctx, []domain.BlockedID{decided[0].ID}, domain.Dismissed, "Mia", time.Now()); err != nil {
		t.Fatal(err)
	}
	read, err := s.InboxOf(ctx, "Mia", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Blocked) != 1 || read.Blocked[0].Host != "open.example" || len(read.Tasks) != 1 || read.Tasks[0].ID != "t1" {
		t.Fatalf("blocked %+v and tasks %+v, want the open request seen since the window and its task", read.Blocked, read.Tasks)
	}
}

func TestAnAllowForAScopeSettlesTheSameRequestInEveryTaskOfIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	other := newTask("o1", "o1")
	other.Repo.Path = "acme/other"
	ownSpec := newTask("n1", "n1")
	ownSpec.Spec, ownSpec.Event = nil, nil
	for _, task := range []domain.Task{newTask("t1", "t1"), newTask("t2", "t2"), other, ownSpec} {
		mustCreate(t, s, task)
	}
	for _, task := range []string{"t1", "t2", "o1", "n1"} {
		recordHit(t, s, task, "version.rustfs.com", time.Now())
	}
	recordHit(t, s, "t1", "else.example", time.Now())
	asked := domain.BlockedHit{Task: "t2", Proxy: domain.BoxProxy, Host: "version.rustfs.com", Port: 443, Method: "POST", Path: "/", Entry: "GET /", Reason: domain.DenyAsk, At: time.Now()}
	if err := s.RecordBlocked(ctx, asked); err != nil {
		t.Fatal(err)
	}
	open := func() string { return openRequests(t, s, "t1", "t2", "o1", "n1") }
	scope := domain.BlockedScope{Lines: []domain.BlockedLine{{Host: "version.rustfs.com", Port: 443, Entry: "GET /"}}, File: "specs/review.yaml"}
	if n, err := s.SettleBlocked(ctx, scope, domain.AllowedTaskSpec, "Mia", time.Now()); err != nil || n != 3 {
		t.Fatalf("the saved task's allow settled %d, %v; want t1, t2 and o1", n, err)
	}
	if got, want := open(), "t1 else.example GET, t2 version.rustfs.com POST, n1 version.rustfs.com GET"; got != want {
		t.Fatalf("open after the saved task's allow: %q, want %q", got, want)
	}
	scope.File, scope.Repo = "", domain.Repo{Host: "forge.example", Path: "acme/shop"}
	if n, err := s.SettleBlocked(ctx, scope, domain.AllowedRepo, "Mia", time.Now()); err != nil || n != 1 {
		t.Fatalf("the repository's allow settled %d, %v; want n1 alone", n, err)
	}
}

func openRequests(t *testing.T, s *Store, tasks ...domain.TaskID) string {
	t.Helper()
	var out []string
	for _, task := range tasks {
		list, err := s.BlockedRequests(context.Background(), task)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range list {
			if b.Decision == domain.Undecided {
				out = append(out, string(task)+" "+b.Host+" "+string(b.Method))
			}
		}
	}
	return strings.Join(out, ", ")
}

// flipBox stands in for the secret box: it hides the value by inverting its bytes.
type flipBox struct{}

func flip(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = ^c
	}
	return out
}

func (flipBox) Seal(plain []byte) ([]byte, string, error)    { return flip(plain), "k", nil }
func (flipBox) Open(sealed []byte, _ string) ([]byte, error) { return flip(sealed), nil }

func assertSealedPushKey(t *testing.T, s *Store) {
	t.Helper()
	var stored []byte
	if err := s.db.QueryRow(context.Background(), "SELECT private_key FROM web_push_key").Scan(&stored); err != nil || bytes.Contains(stored, []byte("priv")) {
		t.Fatalf("stored %q, %v, want it sealed", stored, err)
	}
}

func TestThePushKeyIsMadeOnceAndSharedAndPushersAreTheOnesWithPush(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	made := 0
	mint := func() (string, string, error) { made++; return "pub", "priv", nil }
	for range 2 {
		if pub, priv, err := s.PushKey(ctx, flipBox{}, mint); err != nil || pub != "pub" || priv != "priv" {
			t.Fatalf("key %q %q, %v", pub, priv, err)
		}
	}
	assertSealedPushKey(t, s)
	if made != 1 {
		t.Fatalf("made the key %d times", made)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO people (forge_host, forge_user_id, login, name, updated_at) VALUES ('github.com', '1', 'a', 'A', now()), ('github.com', '2', 'b', 'B', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO person_repositories (forge_host, forge_user_id, repositories, fetched_at)
		VALUES ('github.com', '1', '[{"repo":"github.com/o/r","push":true}]', now()), ('github.com', '2', '[{"repo":"github.com/o/r","push":false}]', now())`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PushPeople(ctx, domain.Repo{Host: "github.com", Path: "o/r"}); err != nil || len(got) != 1 || got[0] != "github.com/1" {
		t.Fatalf("pushers %v, %v", got, err)
	}
}

func TestTheInboxReadsTheRequestsDecidedSinceTheWindowWithTheirTasks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	since := time.Now().Add(-30 * 24 * time.Hour)
	for _, id := range []string{"t1", "t2", "t3"} {
		mustCreate(t, s, newTask(id, domain.Revision(id)))
	}
	for _, id := range []string{"t1", "t2", "t3"} {
		recordHit(t, s, id, id+".example", time.Now())
	}
	decide := func(task string, at time.Time) {
		t.Helper()
		got, err := s.BlockedRequests(ctx, domain.TaskID(task))
		if err != nil || len(got) != 1 {
			t.Fatalf("%s holds %v, %v", task, got, err)
		}
		if err := s.DecideBlocked(ctx, []domain.BlockedID{got[0].ID}, domain.AllowedRepo, "Ken", at); err != nil {
			t.Fatal(err)
		}
	}
	decide("t2", time.Now())
	decide("t3", since.Add(-time.Hour))
	read, err := s.InboxOf(ctx, "Mia", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Decided) != 1 || read.Decided[0].Host != "t2.example" || read.Decided[0].DecidedBy != "Ken" || len(read.DecidedTasks) != 1 || read.DecidedTasks[0].ID != "t2" {
		t.Fatalf("decided %+v with tasks %+v, want t2's decision by Ken and its task, not t3's from before the window or t1's open one", read.Decided, read.DecidedTasks)
	}
}

func TestTheInboxReadsThePersonsHeldBoxesThatHoldOpenRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Now().UTC()
	boxOf := func(owner domain.Person, name domain.BoxName) domain.Box {
		b, err := s.MakeBox(ctx, domain.Box{Owner: owner, Name: name, State: domain.HeldBoxRunning, CreatedAt: at, ChangedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	mine, quiet, theirs := boxOf("kai", "api"), boxOf("kai", "web"), boxOf("Mia", "api")
	recordHit(t, s, string(mine.Key), "fonts.example", at)
	recordHit(t, s, string(theirs.Key), "fonts.example", at)
	read, err := s.InboxOf(ctx, "kai", at.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Boxes) != 1 || read.Boxes[0].Key != mine.Key || len(read.Blocked) != 2 || len(read.Tasks) != 0 {
		t.Fatalf("boxes %+v, blocked %d, tasks %d; want kai's Box %s alone, not %s with none or %s of Mia's", read.Boxes, len(read.Blocked), len(read.Tasks), mine.Key, quiet.Key, theirs.Key)
	}
}
