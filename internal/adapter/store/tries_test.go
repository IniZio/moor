package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/IniZio/moor/internal/adapter/store/migrations"
	"github.com/IniZio/moor/internal/domain"
)

func TestATaskKeepsItsNewestUsageAndItsLockTakesTheFirstModel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	locked, bare := newTask("t1", "r1"), newTask("t2", "r2")
	mustCreate(t, s, locked)
	mustCreate(t, s, bare)
	if _, err := s.KeepLock(ctx, locked.ID, domain.Lock{Repos: []domain.LockRepo{{Repo: "forge.example/acme/shop"}}, Unknown: map[string]string{"model": "not read yet"}}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []domain.Usage{{Steps: 3, Tokens: 900, Model: "model-a"}, {Steps: 7, Tokens: 2100, Model: "model-b"}} {
		if err := s.KeepUsage(ctx, locked.ID, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.KeepUsage(ctx, bare.ID, domain.Usage{Steps: 1, Tokens: 10}); err != nil {
		t.Fatalf("a task with no lock keeps its usage: %v", err)
	}
	got, err := s.Usages(ctx, []domain.TaskID{locked.ID, bare.ID, "t9"})
	if err != nil || len(got) != 2 || got[locked.ID] != (domain.Usage{Steps: 7, Tokens: 2100, Model: "model-b"}) {
		t.Fatalf("usages %+v, %v", got, err)
	}
	if l, err := readLock(ctx, s.db, locked.ID); err != nil || l.Model != "model-a" || len(l.Unknown) != 0 {
		t.Fatalf("the lock is %+v, %v, want the first model and nothing unknown", l, err)
	}
}

func TestAnExperimentReadsItsArmFromEachLockNewestFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	locks := map[domain.TaskID]map[string]string{
		"t1": {"launcher": "claude"}, "t2": {"launcher": "grok", "other": "x"}, "t3": {"other": "y"}, "t4": nil,
	}
	for i, id := range []domain.TaskID{"t1", "t2", "t3", "t4"} {
		task := newTask(string(id), domain.Revision("r"+string(id)))
		task.CreatedAt = task.CreatedAt.Add(time.Duration(i) * time.Minute)
		mustCreate(t, s, task)
		if _, err := s.KeepLock(ctx, id, domain.Lock{Repos: []domain.LockRepo{{Repo: "forge.example/acme/shop"}}, Experiments: locks[id]}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ExperimentTasks(ctx, "launcher", 10)
	want := []domain.TryTask{{Task: "t2", Arm: "grok", Case: "review"}, {Task: "t1", Arm: "claude", Case: "review"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("tasks %+v, %v, want %+v", got, err, want)
	}
	if got, err := s.ExperimentTasks(ctx, "launcher", 1); err != nil || len(got) != 1 || got[0].Task != "t2" {
		t.Fatalf("limit 1 gave %+v, %v", got, err)
	}
	if got, err := s.ExperimentTasks(ctx, "gone", 10); err != nil || len(got) != 0 {
		t.Fatalf("an experiment no lock names gave %+v, %v", got, err)
	}
}

func TestATryKeepsItsTasksInStartOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	for _, id := range []string{"t1", "t2", "t3", "t4"} {
		mustCreate(t, s, newTask(id, domain.Revision("r"+id)))
	}
	in := domain.HomeTry{TryStart: domain.TryStart{Spec: "quick check", Change: domain.HomeRefs{Ref: "drop-skill"}, N: 1}, By: "Mia", Tasks: []domain.TryTask{
		{Task: "t1", Arm: domain.ArmCand, Case: "acme/shop"},
		{Task: "t2", Arm: domain.ArmBase, Case: "acme/shop"},
		{Task: "t3", Arm: domain.ArmCand, Case: "acme/docs"},
		{Task: "t4", Arm: domain.ArmBase, Case: "acme/docs"},
	}}
	id, err := s.AddTry(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadTry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec != in.Spec || got.Change != in.Change || got.By != "Mia" || !slices.Equal(got.Tasks, in.Tasks) || !slices.Equal(got.Cases, []string{"acme/shop", "acme/docs"}) {
		t.Fatalf("loaded %+v, want %+v", got, in)
	}
	if _, err := s.LoadTry(ctx, id+1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a try that is not there gave %v", err)
	}
}

func TestASpecTryKeepsItsVersionsOrItsDraft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "r1"))
	for _, c := range []domain.SpecVersions{{Version: 4, Base: 2}, {Text: "name: quick check\n", Base: 3}} {
		id, err := s.AddTry(ctx, domain.HomeTry{TryStart: domain.TryStart{Spec: "quick check", Change: c, N: 1}, By: "Mia", Tasks: []domain.TryTask{{Task: "t1", Arm: domain.ArmCand, Case: "acme/shop"}}})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := s.LoadTry(ctx, id); err != nil || got.Change != c {
			t.Errorf("the Try of %+v read back as %#v, %v", c, got.Change, err)
		}
	}
}

// A tries row written before the spec columns existed reads as a home Try once they arrive.
func TestATryRowFromBeforeSpecTriesReadsAsAHomeTry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dsn := schemaDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	old, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.UpTo(ctx, 58); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO tries (spec, home_ref, base_ref, runs, created_by) VALUES ('quick check', 'drop-skill', 'main', 2, 'Mia')"); err != nil {
		t.Fatal(err)
	}
	got, err := openStore(t, dsn).LoadTry(ctx, 1)
	if err != nil || got.Change != (domain.HomeRefs{Ref: "drop-skill", BaseRef: "main"}) || got.N != 2 {
		t.Fatalf("the old row read as %+v, %v", got, err)
	}
}

// A task of a Try that began before arm_run existed gets its own id as its arm run, so the next release still knows it measures.
func TestAnEarlierTryTaskGetsItsArmRunWhenTheColumnArrives(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, up := migratedTo(t, 76)
	const insert = "INSERT INTO tasks (id, repo_host, repo_path, prompt, state, version, created_at, spec_name, spec_file, event_source, event_group, event_rev) VALUES ($1, 'forge.example', 'acme/shop', 'p', 'done', 1, now(), 'check', 'check.yaml', 'github', $2, 'rev')"
	for _, row := range [][]any{{"try-task", "pr-7+try-41"}, {"real-task", "pr-7"}} {
		if _, err := db.ExecContext(ctx, insert, row...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO tasks (id, repo_host, repo_path, prompt, state, version, created_at) VALUES ('free-task', 'forge.example', 'acme/shop', 'p', 'done', 1, now())"); err != nil {
		t.Fatal(err)
	}
	if _, err := up.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"try-task": "try-task", "real-task": "", "free-task": ""} {
		var got string
		if err := db.QueryRowContext(ctx, "SELECT arm_run FROM tasks WHERE id = $1", id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("the arm run of %s is %q, want %q", id, got, want)
		}
	}
}

// A Try's task that an older replica wrote with no arm run gets its own id, and then the database refuses such a row.
func TestATryTaskLeftWithoutAnArmRunGetsItThenTheDatabaseRefusesOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, up := migratedTo(t, 77)
	const insert = "INSERT INTO tasks (id, repo_host, repo_path, prompt, state, version, created_at, spec_name, spec_file, event_source, event_group, event_rev, arm_run) VALUES ($1, 'forge.example', 'acme/shop', 'p', 'done', 1, now(), 'check', 'check.yaml', 'github', $2, $1, $3)"
	for _, row := range [][]any{{"left-empty", "pr-7+try-left-empty", ""}, {"armed", "pr-7+try-armed", "armed"}, {"real-task", "pr-7", ""}} {
		if _, err := db.ExecContext(ctx, insert, row...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := up.Up(ctx); err != nil {
		t.Fatal(err)
	}
	armRunsAre(t, db, map[string]string{"left-empty": "left-empty", "armed": "armed", "real-task": ""})
	if _, err := db.ExecContext(ctx, insert, "late", "pr-7+try-late", ""); err == nil {
		t.Error("the database kept a task whose group has a Try's ending and no arm run")
	}
	if _, err := db.ExecContext(ctx, "UPDATE tasks SET arm_run = '' WHERE id = 'armed'"); err == nil {
		t.Error("the database let a Try's task lose its arm run")
	}
}

func armRunsAre(t *testing.T, db *sql.DB, want map[string]string) {
	t.Helper()
	for id, w := range want {
		var got string
		if err := db.QueryRowContext(context.Background(), "SELECT arm_run FROM tasks WHERE id = $1", id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != w {
			t.Errorf("the arm run of %s is %q, want %q", id, got, w)
		}
	}
}

// migratedTo opens a fresh schema and migrates it up to version, leaving the provider to migrate on.
func migratedTo(t *testing.T, version int64) (*sql.DB, *goose.Provider) {
	t.Helper()
	db, err := sql.Open("pgx", schemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	return db, p
}

// A tries row changes the home ref, the saved task or both, and a saved task change is a draft or a saved version, one of the two.
func TestATryRowChangesOneThing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	for _, row := range []struct{ cols, values string }{
		{"home_ref, base_version", "'drop-skill', 1"},
		{"spec_text, spec_version, base_version", "'name: x', 2, 1"},
		{"base_version", "1"},
		{"spec_version", "2"},
		{"home_ref, spec_text, spec_version, base_version", "'drop-skill', 'name: x', 2, 1"},
	} {
		q := "INSERT INTO tries (spec, base_ref, runs, created_by, " + row.cols + ") VALUES ('quick check', '', 1, 'Mia', " + row.values + ")"
		if _, err := s.db.Exec(ctx, q); err == nil {
			t.Errorf("the row of %s kept", row.cols)
		}
	}
}

func TestATryKeptWithAKeyIsFoundByItsPersonAndKeyAndNoOtherDoesTheSameKeyTwice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "r1"))
	try := domain.HomeTry{
		TryStart: domain.TryStart{Spec: "Dependency check", Cases: []string{"example-org/shop-web"}, Change: domain.SpecVersions{Version: 1, Base: 2}, N: 1, Key: "nightly"},
		By:       "github.com/1", Tasks: []domain.TryTask{{Task: "t1", Arm: domain.ArmCand, Case: "example-org/shop-web"}},
	}
	id, err := s.AddTry(ctx, try)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.TryByKey(ctx, "github.com/1", "nightly")
	if err != nil || got.ID != id || got.Key != "nightly" || len(got.Tasks) != 1 || got.Change != (domain.SpecVersions{Version: 1, Base: 2}) {
		t.Fatalf("the Try of the key is %+v, %v, want try %d", got, err, id)
	}
	if _, err := s.TryByKey(ctx, "github.com/2", "nightly"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another person's read of the key: %v, want not found", err)
	}
	if _, err := s.TryByKey(ctx, "github.com/1", "other"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a key that started none: %v, want not found", err)
	}
	if _, err := s.AddTry(ctx, try); err == nil {
		t.Error("the same person kept a second Try under one key")
	}
	other := try
	other.By, other.Tasks = "github.com/2", nil
	if _, err := s.AddTry(ctx, other); err != nil {
		t.Errorf("another person's Try under the same key: %v", err)
	}
	unkeyed := try
	unkeyed.Key = ""
	for range 2 {
		if _, err := s.AddTry(ctx, unkeyed); err != nil {
			t.Errorf("a Try with no key: %v", err)
		}
	}
}

func TestATasksTryChangeIsTheChangeOfTheTryThatStartedIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "r1"))
	mustCreate(t, s, newTask("t2", "r2"))
	draft := domain.SpecVersions{Text: "name: quick check\n", Base: 3}
	if _, err := s.AddTry(ctx, domain.HomeTry{TryStart: domain.TryStart{Spec: "quick check", Change: draft, N: 1}, By: "Mia", Tasks: []domain.TryTask{{Task: "t1", Arm: domain.ArmCand, Case: "acme/shop"}}}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.TryChangeOf(ctx, "t1"); err != nil || got != draft {
		t.Errorf("the Try change of t1 is %#v, %v, want %#v", got, err, draft)
	}
	if _, err := s.TryChangeOf(ctx, "t2"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a task no Try started gave %v", err)
	}
}
