package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// dropWaiters ends the connection of each statement that waits on the lock, as a dropped connection ends a write.
func (l *heldLock) dropWaiters() {
	l.t.Helper()
	pid := l.conn.PgConn().PID()
	if _, err := l.tx.Exec(context.Background(), "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))", int(pid)); err != nil {
		l.t.Fatal(err)
	}
}

// leaseRunsOut ends the claim on ask now, as its lease running out does.
func (r *claimRig) leaseRunsOut(ask domain.Ask) {
	r.t.Helper()
	conn, err := pgx.Connect(context.Background(), r.dsn)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(), "UPDATE asks SET deciding_until = now() - interval '1 second' WHERE id = $1 AND deciding_until IS NOT NULL", ask.ID); err != nil {
		r.t.Fatal(err)
	}
}

// applyAnswerHeld starts an Apply of ask and holds its answer's write on the ask's row once its save landed. It gives
// the lock on the row and the Apply's outcome.
func (r *claimRig) applyAnswerHeld(ask domain.Ask) (*heldLock, <-chan error) {
	r.t.Helper()
	saves := holdLock(r.t, r.dsn, "LOCK TABLE task_specs IN SHARE ROW EXCLUSIVE MODE")
	done := make(chan error, 1)
	go func() {
		got, err := r.decide(ask, domain.ApplyAnswer)
		if err == nil && got.Answer != domain.ApplyAnswer {
			err = errors.New("the Apply recorded " + got.Answer)
		}
		done <- err
	}()
	saves.waits()
	answers := holdLock(r.t, r.dsn, "SELECT 1 FROM asks WHERE id = $1 FOR UPDATE", ask.ID)
	saves.release()
	answers.waits()
	return answers, done
}

// An answer write that waits longer than five seconds after the save still records the Apply, within its claim.
func TestAnApplyWhoseAnswerWaitsPastFiveSecondsIsStillRecorded(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	r.a.limits.answer = 500 * time.Millisecond
	ask := r.proposal()
	answers, done := r.applyAnswerHeld(ask)
	time.Sleep(r.a.limits.answering() + 500*time.Millisecond)
	answers.release()
	if err := <-done; err != nil {
		t.Errorf("the Apply: %v, want it recorded", err)
	}
	if v := r.version(ask); v != 2 {
		t.Errorf("the saved task is v%d, want v2", v)
	}
}

// The save lands but the answer's write fails: once the claim ends, an Apply after it is refused as stale, the ask
// ends stale, and nothing is recorded as applied.
func TestAnApplyAfterASavedApplyWhoseAnswerFailedIsStale(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	ask := r.proposal()
	answers, done := r.applyAnswerHeld(ask)
	answers.dropWaiters()
	answers.release()
	if err := <-done; !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "the answer was not recorded") {
		t.Fatalf("the first Apply: %v, want it told the answer is not recorded", err)
	}
	if v := r.version(ask); v != 2 {
		t.Fatalf("the saved task is v%d after the first Apply, want v2", v)
	}
	r.leaseRunsOut(ask)
	got, err := r.decide(ask, domain.ApplyAnswer)
	t.Logf("the second Apply: %+v, %v", got.Answer, err)
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "stale") || got.Answer != domain.StaleAnswer {
		t.Errorf("the second Apply: %q by %q, %v; want it refused and the ask stale", got.Answer, got.By, err)
	}
	if v := r.version(ask); v != 2 {
		t.Errorf("the saved task is v%d, want v2 as the first Apply saved it", v)
	}
}

// The save runs past its limit and does not land: the person hears one plain sentence that does not claim nothing
// changed, and an Apply after it saves the change.
func TestAnApplyWhoseSaveRunsOutOfTimeSaysSoPlainly(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
	r.a.limits.save = 1500 * time.Millisecond
	ask := r.proposal()
	saves := holdLock(t, r.dsn, "LOCK TABLE task_specs IN SHARE ROW EXCLUSIVE MODE")
	_, err := r.decide(ask, domain.ApplyAnswer)
	saves.free()
	saves.release()
	t.Logf("the Apply: %v", err)
	if !errors.Is(err, domain.ErrRefused) || !strings.HasSuffix(err.Error(), "refused: "+saveUnknownLine) {
		t.Errorf("the Apply: %v, want the plain sentence", err)
	}
	if got, err := r.decide(ask, domain.ApplyAnswer); err != nil || got.Answer != domain.ApplyAnswer || r.version(ask) != 2 {
		t.Errorf("an Apply after it: %+v, %v, saved task v%d; want it applied as v2", got, err, r.version(ask))
	}
}
