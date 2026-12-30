package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// holdMigrationLock holds the migration lock of dsn's schema, as a replica mid-migration does, until release.
func holdMigrationLock(t *testing.T, dsn string) (release func()) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	id, err := migrationLockID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", id); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", id); err != nil {
			t.Error(err)
		}
	}
}

// A second replica does not migrate while the first holds its schema's lock, and opens once it is released.
func TestAStoreWaitsForItsSchemasMigrationLock(t *testing.T) {
	t.Parallel()
	dsn := schemaDSN(t)
	release := holdMigrationLock(t, dsn)
	type opened struct {
		s   *Store
		err error
	}
	done := make(chan opened, 1)
	go func() {
		s, err := Open(context.Background(), dsn)
		done <- opened{s, err}
	}()
	select {
	case o := <-done:
		if o.s != nil {
			o.s.Close()
		}
		t.Fatalf("opened while its schema's migration lock was held: %v", o.err)
	case <-time.After(2 * time.Second):
	}
	release()
	o := <-done
	if o.err != nil {
		t.Fatalf("open after the lock was released: %v", o.err)
	}
	defer o.s.Close()
	if n, want := count(t, o.s, "SELECT count(*) FROM goose_db_version WHERE version_id > 0"), len(migrationNames(t)); n != want {
		t.Errorf("%d migrations recorded, want %d", n, want)
	}
}

func TestMigrationsInOtherSchemasDoNotWait(t *testing.T) {
	t.Parallel()
	holdMigrationLock(t, schemaDSN(t))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	began := time.Now()
	s, err := Open(ctx, schemaDSN(t))
	if err != nil {
		t.Fatalf("open in another schema while one is held: %v", err)
	}
	s.Close()
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("opening in another schema took %v", took)
	}
}
