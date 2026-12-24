package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// roomWrites counts, on the database at dsn, the updates of a machine row that set its room and those that cleared it.
// A trigger counts them, so an update that sets the room it already has counts too.
func roomWrites(t *testing.T, dsn string) func() (stored, cleared int) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	for _, q := range []string{
		"CREATE TABLE room_writes (stored int NOT NULL, cleared int NOT NULL)",
		"INSERT INTO room_writes VALUES (0, 0)",
		`CREATE FUNCTION count_room() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			IF NEW.room IS NULL THEN UPDATE room_writes SET cleared = cleared + 1; ELSE UPDATE room_writes SET stored = stored + 1; END IF;
			RETURN NEW; END $$`,
		"CREATE TRIGGER count_room AFTER UPDATE OF room ON machines FOR EACH ROW EXECUTE FUNCTION count_room()",
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return func() (int, int) {
		var stored, cleared int
		if err := conn.QueryRow(ctx, "SELECT stored, cleared FROM room_writes").Scan(&stored, &cleared); err != nil {
			t.Fatal(err)
		}
		return stored, cleared
	}
}

func roomOf(t *testing.T, db *store.Store, id string) *domain.Room {
	t.Helper()
	m, err := db.Machine(context.Background(), domain.RunnerID(id))
	if err != nil {
		t.Fatal(err)
	}
	return m.Room
}

func hasRoom(t *testing.T, db *store.Store, id string) func() bool {
	return func() bool { return roomOf(t, db, id) != nil }
}

func settled(t *testing.T, db *store.Store, id string, writes func() (int, int)) int {
	t.Helper()
	eventually(t, "the machine's room stored", hasRoom(t, db, id))
	time.Sleep(300 * time.Millisecond)
	stored, _ := writes()
	return stored
}

func TestThePassStoresTheRoomOfItsMachineRowOnlyWhenItChanged(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p := startReplica(t, dsn, "127.0.0.1:0")
	p.withRepos()
	writes := roomWrites(t, dsn)
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.slots = 2
	m.run(t, p.addr)
	before := settled(t, db, m.id, writes)
	if got := roomOf(t, db, m.id); got.Slots != 2 || got.Free != 2 || len(got.Holders) != 0 {
		t.Fatalf("the idle machine's room is %+v, want 2 slots, 2 free, no holders", *got)
	}
	time.Sleep(time.Second)
	if after, _ := writes(); after != before {
		t.Fatalf("the room was stored %d more times over 20 passes with nothing changed, want none", after-before)
	}
	id := p.startTask("Fix the checkout")
	eventually(t, "the room holds the task", func() bool {
		r := roomOf(t, db, m.id)
		return r != nil && slices.Contains(r.Holders, id) && r.Free == 1
	})
	if after, _ := writes(); after <= before {
		t.Errorf("the room changed and was stored %d times in all, want more than %d", after, before)
	}
}

func TestTheFirstPassOfARelinkedRunnerStoresTheRoomAgainThoughTheRowHoldsIt(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p := startReplica(t, dsn, "127.0.0.1:0")
	writes := roomWrites(t, dsn)
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	before := settled(t, db, m.id, writes)
	held := *roomOf(t, db, m.id)
	addr := p.addr
	p.stop()
	again := startReplica(t, dsn, addr)
	eventually(t, "the runner linked again", func() bool { return again.machines("Mia")[m.id].State == "linked" })
	eventually(t, "the new link stored the room", func() bool { after, _ := writes(); return after > before })
	if got := roomOf(t, db, m.id); got == nil || !got.Same(held) {
		t.Errorf("the room after the relink is %+v, want %+v", got, held)
	}
}

func TestAPassThatFailsClearsTheRoomOfItsMachineRow(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p := startReplica(t, dsn, "127.0.0.1:0")
	writes := roomWrites(t, dsn)
	_, db := p.tasks()
	m := enrol(t, p, "host-a")
	m.run(t, p.addr)
	before := settled(t, db, m.id, writes)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if _, err := conn.Exec(ctx, "ALTER TABLE tasks RENAME TO tasks_away"); err != nil {
		t.Fatal(err)
	}
	has := func() bool {
		var some bool
		if err := conn.QueryRow(ctx, "SELECT room IS NOT NULL FROM machines WHERE id = $1", m.id).Scan(&some); err != nil {
			t.Fatal(err)
		}
		return some
	}
	eventually(t, "the failed pass cleared the room", func() bool { return !has() })
	time.Sleep(300 * time.Millisecond)
	if _, cleared := writes(); cleared != 1 {
		t.Errorf("the room was cleared %d times over several failed passes, want once", cleared)
	}
	if _, err := conn.Exec(ctx, "ALTER TABLE tasks_away RENAME TO tasks"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the next pass stored the room again", func() bool { after, _ := writes(); return after > before && has() })
}
