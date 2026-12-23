package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func count(t *testing.T, conn *pgx.Conn, query string) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(context.Background(), query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// seededTry seeds the Try twice into a schema of its own, and gives its store and a connection to count in.
func seededTry(t *testing.T) (*store.Store, *pgx.Conn) {
	t.Helper()
	dsn := pgtest.SchemaDSN(t)
	ctx := context.Background()
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	now := time.Now().UTC()
	for _, seed := range []func(context.Context, *store.Store, time.Time) error{seedSavedTask, seedRegression, seedTry, seedTry} {
		if err := seed(ctx, db, now); err != nil {
			t.Fatal(err)
		}
	}
	return db, conn
}

func TestTheSeededTryHoldsEveryRowItsPagesDrawAndSeedsOnce(t *testing.T) {
	_, conn := seededTry(t)
	for query, want := range map[string]int{
		"SELECT count(*) FROM tries":                                       1,
		"SELECT count(*) FROM try_tasks":                                   4,
		"SELECT count(*) FROM tasks WHERE arm_run <> ''":                   6,
		"SELECT count(*) FROM tasks WHERE arm_run = id":                    4,
		"SELECT count(*) FROM tasks WHERE arm_run <> id AND arm_run <> ''": 2,
		"SELECT count(*) FROM shadow_copies":                               6,
		"SELECT count(*) FROM kept_proposals":                              2,
		"SELECT count(*) FROM blocked_requests":                            1,
		"SELECT count(*) FROM task_usage":                                  6,
		"SELECT count(*) FROM task_events WHERE data->>'text' = 'copy of example-org/school-web ready in 41 s, 212 MB'": 1,
		"SELECT count(*) FROM task_events WHERE data->>'to' = 'waiting'":                                                2,
	} {
		if got := count(t, conn, query); got != want {
			t.Errorf("%s: %d, want %d", query, got, want)
		}
	}
}

func TestTheSeededTrysArmsPassAndFailAndWorkTheMinutesTheMockShows(t *testing.T) {
	db, conn := seededTry(t)
	ctx := context.Background()
	try, err := db.LoadTry(ctx, 1)
	if err != nil || len(try.Tasks) != 4 || len(try.Cases) != 2 {
		t.Fatalf("the Try %+v, %v", try, err)
	}
	for i, want := range []struct{ word, minutes string }{{"pass", "9.8"}, {"fail", "11.2"}, {"pass", "4.1"}, {"pass", "4.6"}} {
		id := try.Tasks[i].Task
		versions, err := db.Versions(ctx, id)
		if err != nil || len(versions) != 1 || domain.VerdictWord(versions[0].Line) != want.word {
			t.Errorf("task %s results %+v (%v), want a %s", id, versions, err, want.word)
		}
		if got := fmt.Sprintf("%.1f", armMinutes(t, ctx, db, conn, id)); got != want.minutes {
			t.Errorf("arm of task %s worked %s minutes, want %s", id, got, want.minutes)
		}
	}
}

// armMinutes is the minutes the tasks of an arm run worked: for each, the time from the machine taking it to its end,
// less the time it waited for the tasks it started.
func armMinutes(t *testing.T, ctx context.Context, db *store.Store, conn *pgx.Conn, arm domain.TaskID) float64 {
	t.Helper()
	rows, err := conn.Query(ctx, "SELECT id FROM tasks WHERE arm_run = $1", string(arm))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var total time.Duration
	for _, id := range ids {
		task, err := db.Load(ctx, domain.TaskID(id))
		if err != nil {
			t.Fatal(err)
		}
		events, err := db.EventsAfter(ctx, task.ID, 0, 500)
		if err != nil {
			t.Fatal(err)
		}
		began, waited := workedFrom(events)
		total += task.EndedAt.Sub(began) - waited
	}
	return total.Minutes()
}

// workedFrom is when a machine first took the task, and how long it waited for the tasks it started.
func workedFrom(events []domain.EventRow) (began time.Time, waited time.Duration) {
	var waiting time.Time
	for _, e := range events {
		var d domain.StateData
		if e.Kind != domain.KindState || json.Unmarshal(e.Data, &d) != nil {
			continue
		}
		switch {
		case d.To == domain.Starting.String() && began.IsZero():
			began = e.At
		case d.To == domain.Waiting.String():
			waiting = e.At
		case d.From == domain.Waiting.String() && d.To == domain.Running.String():
			waited += e.At.Sub(waiting)
		}
	}
	return began, waited
}
