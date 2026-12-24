package store

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"

	"github.com/pressly/goose/v3"
)

// migratorAt82 is a database that is migrated up to version 82, with the goose provider that migrates it on.
func migratorAt82(t *testing.T) (*sql.DB, *goose.Provider) {
	t.Helper()
	db, err := sql.Open("pgx", schemaDSN(t))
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
	if _, err := up.UpTo(context.Background(), 82); err != nil {
		t.Fatal(err)
	}
	return db, up
}

// A database at the version before the slots column gets it, with 0 on each row that was there.
func TestAMachineRowOfTheVersionBeforeTheSlotsColumnReadsZeroSlots(t *testing.T) {
	ctx := context.Background()
	db, up := migratorAt82(t)
	for _, id := range []string{"m1", "m2"} {
		if _, err := db.ExecContext(ctx, "INSERT INTO machines (id, enrolled_by, created_at) VALUES ($1, 'ann', now())", id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := up.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var rows, zero int
	if err := db.QueryRowContext(ctx, "SELECT count(*), count(*) FILTER (WHERE slots = 0) FROM machines").Scan(&rows, &zero); err != nil {
		t.Fatal(err)
	}
	if rows != 2 || zero != 2 {
		t.Errorf("%d machine rows, %d of them with 0 slots; want 2 and 2", rows, zero)
	}
}
