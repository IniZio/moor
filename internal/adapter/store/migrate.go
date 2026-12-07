package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrate applies the migrations not yet recorded. Goose takes a Postgres advisory lock for the
// run, so replicas that start together apply each one once and the rest find nothing to do. With a schema,
// goose's version table is that schema's too. The lock is named after the schema the connection migrates, so
// stores in other schemas of the same server never wait for it.
func migrate(ctx context.Context, db *sql.DB, schema string) error {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	lockID, err := migrationLockID(ctx, db)
	if err != nil {
		return err
	}
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(lockID), lock.WithLockTimeout(1, 120))
	if err != nil {
		return fmt.Errorf("migration lock: %w", err)
	}
	opts := []goose.ProviderOption{goose.WithSessionLocker(locker)}
	if schema != "" {
		opts = append(opts, goose.WithTableName(schema+".goose_db_version"))
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files, opts...)
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// migrationLockID names the lock after current_schema(), so an empty schema takes the database url's search path.
func migrationLockID(ctx context.Context, db *sql.DB) (int64, error) {
	var id sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT hashtextextended('moor migrate ' || current_schema(), 0)").Scan(&id); err != nil {
		return 0, fmt.Errorf("migration lock: %w", err)
	}
	if !id.Valid {
		return 0, errors.New("migration lock: the search path names no schema that exists")
	}
	return id.Int64, nil
}
