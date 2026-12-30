package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/IniZio/moor/internal/adapter/store/migrations"
	"github.com/IniZio/moor/internal/domain"
)

func TestATryOfASavedTaskAndAHomeRefKeepsBothAndReadsBothBack(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	mustCreate(t, s, newTask("t1", "r1"))
	for _, c := range []domain.SpecVersions{
		{Text: "name: quick check\n", Base: 3, AtHome: domain.HomeRefs{Ref: "cases-json", BaseRef: "main"}},
		{Version: 4, Base: 2, AtHome: domain.HomeRefs{Ref: "cases-json"}},
	} {
		keptAndRead(t, s, c)
		if _, err := s.db.Exec(context.Background(), "DELETE FROM tries"); err != nil {
			t.Fatal(err)
		}
	}
}

// keptAndRead keeps a Try of c over task t1 and fails unless the Try and the task's change both read back as c.
func keptAndRead(t *testing.T, s *Store, c domain.SpecVersions) {
	t.Helper()
	ctx := context.Background()
	id, err := s.AddTry(ctx, domain.HomeTry{TryStart: domain.TryStart{Spec: "quick check", Change: c, N: 1}, By: "Mia", Tasks: []domain.TryTask{{Task: "t1", Arm: domain.ArmCand, Case: "acme/shop"}}})
	if err != nil {
		t.Fatalf("%+v: %v", c, err)
	}
	if got, err := s.LoadTry(ctx, id); err != nil || got.Change != c {
		t.Errorf("the Try of %+v read back as %#v, %v", c, got.Change, err)
	}
	if got, err := s.TryChangeOf(ctx, "t1"); err != nil || got != c {
		t.Errorf("the change of the task of %+v read back as %#v, %v", c, got, err)
	}
}

// A replica on the build before this one writes a home Try and a saved task Try as it always did while the table is
// already migrated, and both read back the same on the build after.
func TestTriesAnOlderReplicaWritesStayWritableAndReadableWhenATryMayChangeBoth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dsn := schemaDSN(t)
	db, up := migratedTo86(t, dsn)
	const home = "INSERT INTO tries (spec, home_ref, base_ref, runs, created_by) VALUES ('quick check', 'drop-skill', 'main', 1, 'Mia')"
	const spec = "INSERT INTO tries (spec, base_ref, spec_text, base_version, runs, created_by) VALUES ('quick check', '', 'name: x', 3, 1, 'Mia')"
	if _, err := db.ExecContext(ctx, home); err != nil {
		t.Fatal(err)
	}
	if _, err := up.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, spec); err != nil {
		t.Fatalf("a saved task Try as the build before writes it: %v", err)
	}
	s := openStore(t, dsn)
	for id, want := range map[domain.TryID]domain.TryChange{1: domain.HomeRefs{Ref: "drop-skill", BaseRef: "main"}, 2: domain.SpecVersions{Text: "name: x", Base: 3}} {
		if got, err := s.LoadTry(ctx, id); err != nil || got.Change != want {
			t.Errorf("try %d read as %#v, %v, want %#v", id, got.Change, err, want)
		}
	}
}

// The table before the build refuses a Try row that keeps both changes, and the migration of this build lets it keep them
// while it still refuses a row that keeps neither.
func TestTheMigrationOfATryOfBothLetsATryRowKeepTheHomeRefAndTheSavedTaskAndStillRefusesNeither(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, up := migratedTo86(t, schemaDSN(t))
	const both = "INSERT INTO tries (spec, home_ref, base_ref, spec_text, base_version, runs, created_by) VALUES ('quick check', 'cases-json', '', 'name: x', 3, 1, 'Mia')"
	const neither = "INSERT INTO tries (spec, base_ref, runs, created_by) VALUES ('quick check', '', 1, 'Mia')"
	if _, err := db.ExecContext(ctx, both); err == nil || !strings.Contains(err.Error(), "tries_one_change") {
		t.Fatalf("before the migration a row of both changes was written, or refused for another reason: %v", err)
	}
	if _, err := up.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, both); err != nil {
		t.Errorf("after the migration a row of both changes is refused: %v", err)
	}
	if _, err := db.ExecContext(ctx, neither); err == nil || !strings.Contains(err.Error(), "tries_one_change") {
		t.Errorf("after the migration a row that keeps no change was written, or refused for another reason: %v", err)
	}
}

// migratedTo86 opens the schema at dsn and migrates it to the build before a Try could change both.
func migratedTo86(t *testing.T, dsn string) (*sql.DB, *goose.Provider) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(context.Background(), 86); err != nil {
		t.Fatal(err)
	}
	return db, p
}
