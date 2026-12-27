package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// heldLock is a Postgres lock a test holds on its own connection, as a slow write holds one.
type heldLock struct {
	t    *testing.T
	conn *pgx.Conn
	tx   pgx.Tx
	once sync.Once
}

func holdLock(t *testing.T, dsn, sql string, args ...any) *heldLock {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
	l := &heldLock{t: t, conn: conn, tx: tx}
	t.Cleanup(l.release)
	return l
}

func (l *heldLock) release() {
	l.once.Do(func() {
		_ = l.tx.Rollback(context.Background())
		_ = l.conn.Close(context.Background())
	})
}

// waits waits until a statement waits on the lock.
func (l *heldLock) waits() {
	l.t.Helper()
	pid := l.conn.PgConn().PID()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var n int
		if err := l.tx.QueryRow(context.Background(), "SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))", int(pid)).Scan(&n); err != nil {
			l.t.Fatal(err)
		}
		if n > 0 {
			return
		}
	}
	l.t.Fatal("no statement waited on the lock in 20 s")
}

// free waits until no statement waits on the lock, as when a cancelled one gave up.
func (l *heldLock) free() {
	l.t.Helper()
	pid := l.conn.PgConn().PID()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var n int
		if err := l.tx.QueryRow(context.Background(), "SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))", int(pid)).Scan(&n); err != nil {
			l.t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
	l.t.Fatal("a statement still waited on the lock after 20 s")
}

// version is the newest version of the saved task ask proposes a change of.
func (r *claimRig) version(ask domain.Ask) int {
	r.t.Helper()
	cur, err := r.a.taskSpecs.Current(context.Background(), ask.Spec.File)
	if err != nil {
		r.t.Fatal(err)
	}
	return cur.N
}

// The held-out start after a save outlasts the caller's time: the answer is still recorded, the saved task is at v2, and
// a Drop after it hears the ask is answered.
func TestAnApplyWhoseHeldOutStartOutlastsTheBoundIsRecordedAndALaterDropHearsItAnswered(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 2*time.Second)
	ask := r.proposal()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := r.a.Answer(ctx, "", ask.ID, domain.ApplyAnswer, "Mia", domain.Sight{})
	if err != nil || got.Answer != domain.ApplyAnswer {
		t.Fatalf("the Apply: %+v, %v; want it recorded", got, err)
	}
	if v := r.version(ask); v != 2 {
		t.Errorf("the saved task is v%d, want v2", v)
	}
	if _, err := r.decide(ask, domain.DropAnswer); !errors.Is(err, domain.ErrRefused) || !strings.HasSuffix(err.Error(), "refused: answered already") {
		t.Errorf("a later Drop: %v, want it told the ask is answered", err)
	}
}

// The caller goes away once the save landed: the answer is still recorded.
func TestAnApplyWhoseCallerGoesAwayAfterTheSaveIsStillRecorded(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	ask := r.proposal()
	saves := holdLock(t, r.dsn, "LOCK TABLE task_specs IN SHARE ROW EXCLUSIVE MODE")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		got domain.Ask
		err error
	}
	done := make(chan result, 1)
	go func() {
		got, err := r.a.Answer(ctx, "", ask.ID, domain.ApplyAnswer, "Mia", domain.Sight{})
		done <- result{got, err}
	}()
	saves.waits()
	answers := holdLock(t, r.dsn, "SELECT 1 FROM asks WHERE id = $1 FOR UPDATE", ask.ID)
	saves.release()
	answers.waits()
	cancel()
	time.Sleep(300 * time.Millisecond)
	answers.release()
	res := <-done
	if res.err != nil || res.got.Answer != domain.ApplyAnswer {
		t.Errorf("the Apply: %+v, %v; want it recorded", res.got, res.err)
	}
	if v := r.version(ask); v != 2 {
		t.Errorf("the saved task is v%d, want v2", v)
	}
}

// The bound runs out before the save: nothing is saved, the ask stays open and unclaimed, and the person hears one plain
// sentence.
func TestAnApplyOutOfTimeBeforeItsSaveSavesNothingAndSaysSoPlainly(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	ask := r.proposal()
	row := holdLock(t, r.dsn, "SELECT 1 FROM asks WHERE id = $1 FOR UPDATE", ask.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err := r.a.Answer(ctx, "", ask.ID, domain.ApplyAnswer, "Mia", domain.Sight{})
	row.free()
	row.release()
	if !errors.Is(err, domain.ErrRefused) || !strings.HasSuffix(err.Error(), "refused: This took too long, so nothing changed. Try again") {
		t.Errorf("the Apply: %v, want the plain sentence", err)
	}
	if v := r.version(ask); v != 1 {
		t.Errorf("the saved task is v%d, want v1", v)
	}
	if got, err := r.decide(ask, domain.DropAnswer); err != nil || got.Answer != domain.DropAnswer {
		t.Errorf("a Drop after it: %+v, %v; want the ask open and unclaimed", got, err)
	}
}

// A decider stalled past its claim wakes while its rival, which claimed after it, saves: the stalled decider's answer
// records nothing, the rival's does, and the record and the saved task agree.
func TestADeciderStalledPastItsClaimRecordsNothingBesideTheRivalWhoClaimedAfter(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	ask := r.proposal()
	stalled, _, err := r.db.ClaimDecision(context.Background(), "", ask.ID, time.Millisecond)
	if err != nil || stalled.Until.IsZero() {
		t.Fatalf("the stalled claim: %+v, %v", stalled, err)
	}
	time.Sleep(50 * time.Millisecond)
	saves := holdLock(t, r.dsn, "LOCK TABLE task_specs IN SHARE ROW EXCLUSIVE MODE")
	type result struct {
		got domain.Ask
		err error
	}
	done := make(chan result, 1)
	go func() {
		got, err := r.decide(ask, domain.ApplyAnswer)
		done <- result{got, err}
	}()
	saves.waits()
	late := r.a
	late.claim = stalled
	_, lateErr := late.answerAsk(context.Background(), "", ask.ID, domain.DropAnswer, "", "Kai")
	saves.release()
	res := <-done
	if !errors.Is(lateErr, store.ErrClaimLost) {
		t.Errorf("the stalled Drop: %v, want %v", lateErr, store.ErrClaimLost)
	}
	if res.err != nil || res.got.Answer != domain.ApplyAnswer || res.got.By != "Mia" {
		t.Errorf("the rival's Apply: %+v, %v; want it recorded", res.got, res.err)
	}
	if v := r.version(ask); v != 2 {
		t.Errorf("the saved task is v%d, want v2 as the record says", v)
	}
}
