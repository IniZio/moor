package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/IniZio/moor/internal/domain"
)

var movedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// madeWith is a Made state of one branch that holds the commits named and one pull request numbered pull.
func madeWith(branch string, pull int, subjects ...string) domain.ShadowMade {
	return domain.ShadowMade{
		Branches: []domain.ShadowBranch{{Name: branch, SHA: "sha-" + branch, Subjects: subjects}},
		Pulls:    []domain.ShadowPull{{Number: pull, Title: "pull " + branch, Head: branch, Base: "main", SHA: "sha-" + branch}},
	}
}

// movedFixture is a database at version 80 that holds a row of the older table for each of four tasks, migrated on to
// the newest version and opened as a store.
type movedFixture struct {
	db *sql.DB
	s  *Store
}

// The tasks the fixture writes, by the id each has: a task of an earlier Try, one spelled with capitals, one whose arm
// already holds a copy of its repository, and one that is no Try's.
const (
	earlierTask = "earlier"
	capitalTask = "capital"
	heldTask    = "held"
	freeTask    = "free"
)

func movedFixtureAt80(t *testing.T) movedFixture {
	t.Helper()
	ctx := context.Background()
	dsn := schemaDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	up, err := goose.NewProvider(goose.DialectPostgres, db, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := up.UpTo(ctx, 80); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	const try = "INSERT INTO tasks (id, repo_host, repo_path, prompt, state, version, created_at, spec_name, spec_file, event_source, event_group, event_rev, arm_run) VALUES ($1, $2, $3, 'p', 'done', 1, now(), 'check', 'check.yaml', 'github', $4, $1, $1)"
	exec(try, earlierTask, "forge.example", "acme/shop", "pr-7+try-"+earlierTask)
	exec(try, capitalTask, "Forge.Example", "Acme/Shop", "pr-7+try-"+capitalTask)
	exec(try, heldTask, "forge.example", "acme/shop", "pr-7+try-"+heldTask)
	exec("INSERT INTO tasks (id, repo_host, repo_path, prompt, state, version, created_at) VALUES ($1, 'forge.example', 'acme/shop', 'p', 'done', 1, now())", freeTask)

	older := func(task string, made domain.ShadowMade, bundle []byte) {
		t.Helper()
		exec("INSERT INTO shadow_made (task_id, made, bundle, saved_at) VALUES ($1, $2, $3, $4)", task, madeDoc(t, made), bundle, movedAt)
	}
	older(earlierTask, madeWith("fix", 3, "second", "first"), []byte("bundle-earlier"))
	older(capitalTask, madeWith("caps", 4, "only"), []byte("bundle-capital"))
	older(heldTask, madeWith("old", 5, "older"), []byte("bundle-held-old"))
	older(freeTask, madeWith("free", 6, "free"), []byte("bundle-free"))

	exec("INSERT INTO shadow_copies (arm_run, repo_host, repo_path, version, made, bundle) VALUES ($1, 'forge.example', 'acme/shop', 7, $2, $3)",
		heldTask, madeDoc(t, madeWith("kept", 9, "kept one", "kept two", "kept three")), []byte("bundle-held-kept"))

	if _, err := up.Up(ctx); err != nil {
		t.Fatal(err)
	}
	return movedFixture{db: db, s: openStore(t, dsn)}
}

func (f movedFixture) copyRow(t *testing.T, arm, host, path string) (version int64, seeded []byte, made string, bundle []byte, savedAt time.Time, found bool) {
	t.Helper()
	err := f.db.QueryRowContext(context.Background(), "SELECT version, seeded, made::text, bundle, saved_at FROM shadow_copies WHERE arm_run = $1 AND repo_host = $2 AND repo_path = $3", arm, host, path).
		Scan(&version, &seeded, &made, &bundle, &savedAt)
	if err == sql.ErrNoRows {
		return 0, nil, "", nil, time.Time{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return version, seeded, made, bundle, savedAt, true
}

// The row of an earlier Try's task moves to the copies table as version 1 with no seed, and the Try counts what it made.
func TestWhatAnEarlierTryMadeMovesToTheCopiesTable(t *testing.T) {
	ctx := context.Background()
	f := movedFixtureAt80(t)
	version, seeded, made, bundle, savedAt, found := f.copyRow(t, earlierTask, "forge.example", "acme/shop")
	if !found {
		t.Fatal("the copy of the earlier Try's task is not in the copies table")
	}
	var sameMade bool
	if err := f.db.QueryRowContext(ctx, "SELECT made = (SELECT made FROM shadow_made WHERE task_id = $1) FROM shadow_copies WHERE arm_run = $1", earlierTask).Scan(&sameMade); err != nil {
		t.Fatal(err)
	}
	if version != 1 || seeded != nil || !sameMade || !bytes.Equal(bundle, []byte("bundle-earlier")) || !savedAt.Equal(movedAt) {
		t.Errorf("the moved row is version %d, seed %q, made %s (same as before %v), bundle %q, saved %v; want version 1, no seed, the same made state, bundle-earlier and %v", version, seeded, made, sameMade, bundle, savedAt, movedAt)
	}
	got, err := f.s.CopiesOfArm(ctx, earlierTask)
	if err != nil || len(got) != 1 {
		t.Fatalf("the copies of the arm are %+v, %v; want one", got, err)
	}
	if r := got[0]; r.Repo != (domain.Repo{Host: "forge.example", Path: "acme/shop"}) || r.Commits() != 2 || len(r.Made.Branches) != 1 || r.Made.Branches[0].Name != "fix" || len(r.Made.Pulls) != 1 || r.Made.Pulls[0].Number != 3 {
		t.Errorf("the arm made %+v; want branch fix with 2 commits and pull request 3", r)
	}
}

// A task whose host and path carry capitals moves under the lower-case key that LoadCopy and the join of a task read.
func TestATaskSpelledWithCapitalsMovesUnderTheLowerCaseKey(t *testing.T) {
	ctx := context.Background()
	f := movedFixtureAt80(t)
	if _, _, _, _, _, found := f.copyRow(t, capitalTask, "forge.example", "acme/shop"); !found {
		t.Error("the copy is not under the lower-case key")
	}
	if _, _, _, _, _, found := f.copyRow(t, capitalTask, "Forge.Example", "Acme/Shop"); found {
		t.Error("the copy is under the spelling with capitals")
	}
	got, found, err := f.s.LoadCopy(ctx, capitalTask, domain.Repo{Host: "Forge.Example", Path: "Acme/Shop"}, 0)
	if err != nil || !found || got.Version != 1 || len(got.Made.Branches) != 1 || got.Made.Branches[0].Name != "caps" || !bytes.Equal(got.Bundle, []byte("bundle-capital")) {
		t.Errorf("LoadCopy gave %+v, found %v, %v; want version 1 with branch caps", got, found, err)
	}
	made, err := f.s.ShadowMade(ctx, capitalTask)
	if err != nil || len(made.Branches) != 1 || made.Branches[0].Name != "caps" {
		t.Errorf("the task's own copy is %+v, %v; want branch caps", made, err)
	}
}

// An arm that already holds a copy of the repository keeps it as it is.
func TestAnArmThatHoldsACopyKeepsItWhenTheOlderRowMoves(t *testing.T) {
	f := movedFixtureAt80(t)
	version, _, made, bundle, _, found := f.copyRow(t, heldTask, "forge.example", "acme/shop")
	if !found {
		t.Fatal("the copy of the arm is gone")
	}
	var kept domain.ShadowMade
	if err := json.Unmarshal([]byte(made), &kept); err != nil {
		t.Fatal(err)
	}
	if version != 7 || len(kept.Branches) != 1 || kept.Branches[0].Name != "kept" || !bytes.Equal(bundle, []byte("bundle-held-kept")) {
		t.Errorf("the copy is version %d, branch %+v, bundle %q; want version 7, branch kept and bundle-held-kept", version, kept.Branches, bundle)
	}
}

// A row of a task that is no Try's has no arm run to move under, and stays out of the copies table.
func TestARowOfATaskWithNoArmRunDoesNotMove(t *testing.T) {
	f := movedFixtureAt80(t)
	var n int
	if err := f.db.QueryRowContext(context.Background(), "SELECT count(*) FROM shadow_copies WHERE arm_run = $1", freeTask).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d copies hold the arm run of a task that has none", n)
	}
	var total int
	if err := f.db.QueryRowContext(context.Background(), "SELECT count(*) FROM shadow_copies").Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Errorf("the copies table holds %d rows, want 3: one for each Try's task", total)
	}
}

// The older table is left as it was, so a replica of the release before still reads it and a revert loses nothing.
func TestTheOlderTableHoldsTheSameRowsAfterTheMove(t *testing.T) {
	f := movedFixtureAt80(t)
	want := map[string]string{earlierTask: "bundle-earlier", capitalTask: "bundle-capital", heldTask: "bundle-held-old", freeTask: "bundle-free"}
	for id, wantBundle := range want {
		var bundle []byte
		var savedAt time.Time
		if err := f.db.QueryRowContext(context.Background(), "SELECT bundle, saved_at FROM shadow_made WHERE task_id = $1", id).Scan(&bundle, &savedAt); err != nil {
			t.Errorf("the row of %s: %v", id, err)
			continue
		}
		if string(bundle) != wantBundle || !savedAt.Equal(movedAt) {
			t.Errorf("the row of %s holds bundle %q saved at %v, want %q at %v", id, bundle, savedAt, wantBundle, movedAt)
		}
	}
	var n int
	if err := f.db.QueryRowContext(context.Background(), "SELECT count(*) FROM shadow_made").Scan(&n); err != nil || n != len(want) {
		t.Errorf("the older table holds %d rows, %v; want %d", n, err, len(want))
	}
}
