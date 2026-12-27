package main

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// racedStore is a replica's transactions in a race: each orders its call to the race's method against the other
// replica's.
type racedStore struct {
	inbound.Store
	side racer
}

func (s racedStore) InTx(ctx context.Context, fn func(inbound.Tx) error) error {
	return s.Store.InTx(ctx, func(tx inbound.Tx) error { return fn(racerTx{tx, s.side}) }) //nolint:wrapcheck // the store names it
}

// mentionReplica is a portal replica's inbound service on the database dsn names, with its own pool, the side it takes in
// a race, and every writer holding an agent key.
func mentionReplica(t *testing.T, dsn string, side racer) (*inbound.Service, *store.Store) {
	t.Helper()
	db, err := store.OpenIn(context.Background(), dsn, "", store.DefaultMaxConns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	cfg := slackCfg
	cfg.OwnKey = func(context.Context, domain.Person, string) error { return nil }
	cfg.PromptForge = func(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error) { return nil, 0, nil }
	events := inbound.New(inbound.Deps{
		Store: racedStore{txStore{db}, side}, Numbers: db, Clock: tasktest.NewClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)), Config: cfg,
		Specs: noSpecs{}, People: db, Threads: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return events, db
}

// writers are the two GitHub writers of the race, by account number, and the person each is linked to.
var writers = map[int64]domain.Person{101: "Kai", 102: "Ana"}

// mentionOn41 is the writer's mention of the App on issue 41 of shop-web, which no task holds.
func mentionOn41(writer int64) domain.Inbound {
	c := domain.Comment{
		Repo: shopWeb, Number: 41, OnIssue: true, ID: writer, AuthorID: writer, Action: domain.CommentCreated, Author: string(writers[writer]),
		Text: "@moor-app why is the cart empty?", Ask: "why is the cart empty?", Mentions: true, CanWrite: true, Surface: "GitHub",
	}
	return domain.Inbound{Source: github.Source, DeliveryID: "d-" + strconv.FormatInt(writer, 10), Event: "issue_comment", Action: "created", Comment: &c}
}

// Two writers mention one new GitHub thread at the same instant, each through its own replica: the first to open the
// thread's row is its starter, whose key runs the one task, and the second's mention reaches that task.
func TestTwoWritersMentioningOneNewGitHubThreadAtOnceStartOneTaskOnTheFirstsKey(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		first, second int64
	}{{"kai first", 101, 102}, {"ana first", 102, 101}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			mentionRace(t, c.first, c.second)
		})
	}
}

func mentionRace(t *testing.T, first, second int64) {
	t.Helper()
	dsn := pgtest.SchemaDSN(t)
	at := newRace("open")
	a, db := mentionReplica(t, dsn, racer{race: at, first: true})
	b, _ := mentionReplica(t, dsn, racer{race: at})
	ctx := context.Background()
	for id, p := range writers {
		if err := db.Link(ctx, domain.Account{Surface: domain.SurfaceGitHub, ID: strconv.FormatInt(id, 10), Login: string(p)}, p, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var got [2]domain.InboundResult
	var errs [2]error
	var wg sync.WaitGroup
	wg.Go(func() { got[0], errs[0] = a.Receive(ctx, mentionOn41(first)) })
	wg.Go(func() { got[1], errs[1] = b.Receive(ctx, mentionOn41(second)) })
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("errors %v", errs)
	}
	if n := countRows(t, dsn, "SELECT count(*) FROM tasks"); n != 1 {
		t.Fatalf("%d tasks, want one and never a second", n)
	}
	th, found, err := db.Thread(ctx, domain.Comment{Repo: shopWeb, Number: 41}.ThreadKey(github.Source))
	if err != nil || !found || th.StartedBy != writers[first] || th.Task == "" {
		t.Fatalf("thread %+v %v %v, want it started by %s, the first", th, found, err, writers[first])
	}
	if got[0].Outcome != "started task "+string(th.Task) || got[1].Outcome != "passed to task "+string(th.Task) {
		t.Errorf("outcomes %q and %q, want the first's start and the second's line passed to it", got[0].Outcome, got[1].Outcome)
	}
}

func countRows(t *testing.T, dsn, query string) int {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	if err := conn.QueryRow(ctx, query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
