package pgtest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func connect(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func exec(t *testing.T, conn *pgx.Conn, sql string) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func dirty(t *testing.T, dsn string) {
	t.Helper()
	conn := connect(t, dsn)
	exec(t, conn, "INSERT INTO surface_links (surface, reason, updated_at) VALUES ('s', 'r', now())")
	exec(t, conn, "INSERT INTO people (forge_host, forge_user_id, login, name, updated_at) VALUES ('h', '1', 'mia', 'Mia', now())")
	exec(t, conn, "INSERT INTO sign_in_sessions (id, forge_host, forge_user_id, started_at, used_at) VALUES ('\\x01', 'h', '1', now(), now())")
	exec(t, conn, "UPDATE secret_generation SET n = 7")
	exec(t, conn, "SELECT nextval('task_numbers')")
}

func rowsIn(t *testing.T, dsn, table string) int {
	t.Helper()
	var n int
	if err := connect(t, dsn).QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func holds(t *testing.T, dsn string) (links, generation, next int) {
	t.Helper()
	conn := connect(t, dsn)
	ctx := context.Background()
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM surface_links").Scan(&links); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, "SELECT n FROM secret_generation").Scan(&generation); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, "SELECT nextval('task_numbers')").Scan(&next); err != nil {
		t.Fatal(err)
	}
	return links, generation, next
}

func TestADatabaseATestUsedIsGivenToTheNextOneAsTheTemplateHoldsIt(t *testing.T) {
	_ = DSN(t)
	var used string
	t.Run("uses it", func(t *testing.T) {
		used = DSN(t)
		dirty(t, used)
	})
	t.Run("takes it", func(t *testing.T) {
		got := DSN(t)
		if got != used {
			t.Fatalf("the next test got %s, want the database %s that the last one left", got, used)
		}
		links, generation, next := holds(t, got)
		if rowsIn(t, got, "people")+rowsIn(t, got, "sign_in_sessions") != 0 {
			t.Error("the reused database still holds the people and sessions the last test put in it")
		}
		if links != 0 || generation != 0 || next != 1 {
			t.Errorf("the reused database holds %d links, a generation of %d and a next number of %d, want 0, 0 and 1", links, generation, next)
		}
	})
}

func TestADatabaseATestChangedTheShapeOfIsDroppedAndNotGivenOn(t *testing.T) {
	_ = DSN(t)
	var changed string
	t.Run("changes it", func(t *testing.T) {
		changed = DSN(t)
		exec(t, connect(t, changed), "ALTER TABLE surface_links ADD COLUMN junk int")
	})
	t.Run("does not get it", func(t *testing.T) {
		got := DSN(t)
		if got == changed {
			t.Fatalf("the next test got %s, whose shape a test changed", got)
		}
		var junk int
		err := connect(t, got).QueryRow(context.Background(), "SELECT count(junk) FROM surface_links").Scan(&junk)
		if err == nil {
			t.Error("the next test's database has the column a test added to another")
		}
	})
}

func TestAConnectionATestLeavesOpenIsEndedBeforeTheNextTestTakesTheDatabase(t *testing.T) {
	_ = DSN(t)
	var left *pgx.Conn
	t.Run("leaves one", func(t *testing.T) {
		var err error
		if left, err = pgx.Connect(context.Background(), DSN(t)); err != nil {
			t.Fatal(err)
		}
	})
	if err := left.Ping(context.Background()); err == nil {
		t.Error("the connection the test left open still answers after its database went back to the spares")
	}
}

func TestEveryTableTheTemplateRefersToIsDeletedAfterTheTablesThatRefer(t *testing.T) {
	base := BaseDSN(t)
	template, err := migratedTemplate(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := referenceOf(context.Background(), base, template)
	if err != nil {
		t.Fatal(err)
	}
	if ref.rank == nil {
		t.Fatal("the template's foreign keys run in a circle, so no order of deletes serves")
	}
	tmpl, err := inDatabase(base, template)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := connect(t, tmpl).Query(context.Background(), referencesSQL)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[foreignKey])
	if err != nil || len(keys) == 0 {
		t.Fatalf("%d foreign keys to check, %v", len(keys), err)
	}
	for _, k := range keys {
		if ref.rank[k.Child] >= ref.rank[k.Parent] {
			t.Errorf("%s refers to %s but is deleted from after it", k.Child, k.Parent)
		}
	}
}

func TestTheLastTestToGiveBackItsDatabaseLeavesNoSpareOnTheServer(t *testing.T) {
	base := BaseDSN(t)
	name := ""
	t.Run("alone", func(t *testing.T) {
		spares.Lock()
		held := spares.using[base]
		spares.Unlock()
		if held != 0 {
			t.Fatalf("%d databases are held before this test takes one", held)
		}
		name = dbName(t, DSN(t))
	})
	var found bool
	if err := connect(t, base).QueryRow(context.Background(), "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if name != "" && found {
		t.Errorf("database %s is still there after the only test that held a database gave it back", name)
	}
}

func dbName(t *testing.T, dsn string) string {
	t.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Database
}
