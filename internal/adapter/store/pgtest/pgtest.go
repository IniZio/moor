// Package pgtest gives a test its own database, or its own schema, on the Postgres that MOOR_TEST_POSTGRES_DSN names.
package pgtest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/IniZio/moor/internal/adapter/store/migrations"
)

// DSNEnv names the server the tests run against.
const DSNEnv = "MOOR_TEST_POSTGRES_DSN"

// BaseDSN returns the DSN the server is named by, skipping the test when none is named: make test-store sets one.
func BaseDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv(DSNEnv)
	if dsn == "" {
		t.Skipf("%s is not set: these tests need a Postgres, run them with make test-store", DSNEnv)
	}
	return dsn
}

// Name returns a schema name no test shares and drops that schema, with whatever the test put in it, when the test
// ends. It does not create the schema.
func Name(t *testing.T) string {
	t.Helper()
	dsn := BaseDSN(t)
	schema := "t_" + randomSuffix(t)
	t.Cleanup(func() {
		ctx := context.Background()
		admin, err := pgx.Connect(ctx, dsn)
		if err != nil {
			return
		}
		_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	return schema
}

// SchemaDSN returns a DSN whose search_path is a fresh schema, dropped when the test ends, so tests share a
// server and nothing else.
func SchemaDSN(t *testing.T) string {
	t.Helper()
	dsn := BaseDSN(t)
	schema := Name(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to %s: %v", DSNEnv, err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("%s must be a postgres:// URL: %v", DSNEnv, err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("application_name", schema+" "+t.Name())
	u.RawQuery = q.Encode()
	return u.String()
}

// DSN returns a DSN for a database of its own that already holds every migration. It is a copy of one template that
// the first caller on the server migrates, so a test pays for a file copy and not for the migrations, and a database a
// finished test leaves is emptied and given to the next test (reuse.go) when others still run, so most pay for neither.
// The role must be allowed to create databases. A test that needs a schema nothing has migrated, or that proves how the
// migrations run, takes SchemaDSN or Name instead.
func DSN(t *testing.T) string {
	t.Helper()
	return lease(t, true)
}

func lease(t *testing.T, reusable bool) string {
	t.Helper()
	base := BaseDSN(t)
	ctx := context.Background()
	template, err := migratedTemplate(ctx, base)
	if err != nil {
		t.Fatalf("migrate the template database: %v", err)
	}
	held, ok := takeSpare(base)
	if !ok {
		held = &spare{name: "t_" + randomSuffix(t)}
		if err := copyTemplate(ctx, base, held.name, template); err != nil {
			t.Cleanup(func() { release(ctx, base, template, held, false) })
			t.Fatal(err)
		}
	}
	copied, err := inDatabase(base, held.name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(ctx, base, template, held, reusable) })
	return copied
}

func copyTemplate(ctx context.Context, base, name, template string) error {
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", DSNEnv, err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		return fmt.Errorf("copy the template database (the role needs CREATEDB): %w", err)
	}
	return nil
}

func dropDatabase(ctx context.Context, base, name string) {
	if admin, err := pgx.Connect(ctx, base); err == nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(ctx)
	}
}

// InSchema is DSN for a store that is given a schema: it returns the DSN of a database of its own and the name of the
// schema that holds the migrated tables there, where nothing is left in the schema the server names by default. The
// template's tables are renamed into it, so the store finds them where OpenIn looks and a test pays for no migration.
func InSchema(t *testing.T) (dsn, schema string) {
	t.Helper()
	dsn = lease(t, false)
	schema = "s_" + randomSuffix(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to %s: %v", DSNEnv, err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "ALTER SCHEMA public RENAME TO "+schema); err != nil {
		t.Fatal(err)
	}
	return dsn, schema
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(suffix)
}

// inDatabase is dsn with the database it names replaced.
func inDatabase(dsn, database string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("%s must be a postgres:// URL: %w", DSNEnv, err)
	}
	u.Path = "/" + database
	return u.String(), nil
}

var templates struct {
	sync.Mutex
	done map[string]error
}

// migratedTemplate returns the name of the database that holds every migration, making it when the server has none
// for these migration files. The name carries a hash of the files, so a server that outlives a migration change
// makes a new one. Test binaries start together, so the server's advisory lock makes one of them migrate and the
// rest wait for it.
func migratedTemplate(ctx context.Context, dsn string) (string, error) {
	hash, err := migrationsHash()
	if err != nil {
		return "", err
	}
	name := "moor_template_" + hash
	templates.Lock()
	defer templates.Unlock()
	if err, ok := templates.done[name]; ok {
		return name, err
	}
	err = makeTemplate(ctx, dsn, name)
	if templates.done == nil {
		templates.done = map[string]error{}
	}
	templates.done[name] = err
	return name, err
}

func migrationsHash() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(migrations.Files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(migrations.Files, path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		h.Write(fmt.Appendf(nil, "%s %d\n", path, len(body)))
		h.Write(body)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("read the migrations: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)[:8]), nil
}

// makeTemplate migrates a database that is named only once it is whole, so a run that dies half way leaves nothing a
// later run would copy.
func makeTemplate(ctx context.Context, dsn, name string) error {
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", DSNEnv, err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", "moor pgtest "+name); err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	var found bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&found); err != nil {
		return fmt.Errorf("look for it: %w", err)
	}
	if found {
		return nil
	}
	building := name + "_building"
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+building+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("clear an earlier try: %w", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+building); err != nil {
		return fmt.Errorf("create it (the role needs CREATEDB): %w", err)
	}
	buildingDSN, err := inDatabase(dsn, building)
	if err != nil {
		return err
	}
	if err := migrateAll(ctx, buildingDSN); err != nil {
		return err
	}
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+building+" RENAME TO "+name); err != nil {
		return fmt.Errorf("name it: %w", err)
	}
	return nil
}

func migrateAll(ctx context.Context, dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open the template database: %w", err)
	}
	defer func() { _ = db.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}
