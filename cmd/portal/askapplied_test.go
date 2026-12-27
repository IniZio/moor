package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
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
	ask := r.proposal()
	answers, done := r.applyAnswerHeld(ask)
	time.Sleep(answerWithin + time.Second)
	answers.release()
	if err := <-done; err != nil {
		t.Errorf("the Apply: %v, want it recorded", err)
	}
	if v := r.version(ask); v != 2 {
		t.Errorf("the saved task is v%d, want v2", v)
	}
}

// The save lands but the answer's write fails: an Apply after it finds its text saved already, records the ask as
// applied, and saves nothing again.
func TestAnApplyAfterASavedApplyWhoseAnswerFailedIsRecordedAndSavesNothingAgain(t *testing.T) {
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
	if err != nil || got.Answer != domain.ApplyAnswer || got.By != "Mia" {
		t.Errorf("the second Apply: %q by %q, %v; want the ask recorded applied", got.Answer, got.By, err)
	}
	if v := r.version(ask); v != 2 {
		t.Errorf("the saved task is v%d, want v2 as the first Apply saved it", v)
	}
}

// The save runs past its limit: the person hears one plain sentence that does not claim nothing changed, and an Apply
// after it finishes the change.
func TestAnApplyWhoseSaveRunsOutOfTimeSaysSoPlainly(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, store.DefaultMaxConns, 0)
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

// proposesDocsAndFonts seeds task 45, running from v1 of the saved task pr-evidence, and its agent's proposal of read on
// docs-site and fonts.example.com, which Mia may apply. It gives the proposed text and the ask.
func (a *app) proposesDocsAndFonts(tk tokens) (string, taskSpecAsk) {
	a.t.Helper()
	a.runsFromSavedEvidence(seeded("45", 1, domain.Running, "Mia"))
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	if _, ok := hostRule(a.boxPolicy(tk, "45"), "fonts.example.com"); ok {
		a.t.Fatal("fonts.example.com is allowed before the Apply")
	}
	proposed := strings.Replace(withDocs(a.t, evidenceSpec), "permissions:\n", "permissions:\n  hosts:\n    - fonts.example.com\n", 1)
	if text, isErr := a.propose("45", map[string]any{"why": "Read the docs", "task_spec": proposed}); isErr {
		a.t.Fatalf("the proposal was refused: %s", text)
	}
	return proposed, a.taskSpecAsks("45")[0]
}

// holdsDocsAndFonts tells whether task 45 runs on v2 of its saved task with read on docs-site and its policy allows
// fonts.example.com.
func (a *app) holdsDocsAndFonts(tk tokens) bool {
	a.t.Helper()
	got, p := a.loadTask("45"), a.boxPolicy(tk, "45")
	_, fonts := hostRule(p, "fonts.example.com")
	return got.SpecVersion == 2 && slices.Equal(got.Grant(docsSite), []domain.ForgeAction{domain.ForgeRead}) && grantsDocs(p) && fonts
}

// Ken saves the proposal's text by hand, which moves no running task: Mia's Apply after it is stale, as the run is
// still on v1 without the access the agent would be told it has.
func TestAnApplyAfterAHandSaveOfTheSameTextIsStaleAndTheRunGainsNothing(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	proposed, ask := a.proposesDocsAndFonts(tk)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: savedEvidence, Base: 1, Text: proposed, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	a.answerAsk("45", ask.ID, "Apply").has(t, http.StatusConflict, "stale, saved task "+savedEvidence+" moved on to v2")
	if asks := a.taskSpecAsks("45"); asks[0].Answer != domain.StaleAnswer {
		t.Errorf("ask %+v, want it stale", asks[0])
	}
	got, p := a.loadTask("45"), a.boxPolicy(tk, "45")
	if _, fonts := hostRule(p, "fonts.example.com"); got.SpecVersion != 1 || got.Grant(docsSite) != nil || grantsDocs(p) || fonts {
		t.Errorf("task 45 at v%d with docs-site %v (policy %v) and fonts %v, want it left at v1 with neither", got.SpecVersion, got.Grant(docsSite), grantsDocs(p), fonts)
	}
}

// The first Apply on a running task saves and moves the task, but its answer's write fails: the Apply after it records
// the ask applied, and the task holds the access it is told it has.
func TestAnApplyOnARunningTaskAfterASavedApplyWhoseAnswerFailedIsRecorded(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	_, ask := a.proposesDocsAndFonts(tk)
	a.applyAnswerLost("task_specs", "45", ask.ID)
	a.answerAsk("45", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	if !a.holdsDocsAndFonts(tk) {
		t.Errorf("task 45 %+v after the second Apply, want it on v2 with docs-site read and fonts.example.com", a.loadTask("45"))
	}
}

// applyAnswerLost has Mia's Apply of ask on task save into table and lose its answer's write, then ends the claim on
// the ask, as its lease running out does.
func (a *app) applyAnswerLost(table, task string, ask int64) {
	a.t.Helper()
	a.answerLost(table, ask, func() reply { return a.answerAsk(task, ask, "Apply") }).has(a.t, http.StatusConflict, "the answer was not recorded")
}

// answerLost has apply, an Apply of ask, save into table and lose its answer's write, then ends the claim on the ask, as
// its lease running out does. It gives apply's reply.
func (a *app) answerLost(table string, ask int64, apply func() reply) reply {
	a.t.Helper()
	saves := holdLock(a.t, a.dsn, "LOCK TABLE "+table+" IN SHARE ROW EXCLUSIVE MODE")
	first := make(chan reply, 1)
	go func() { first <- apply() }()
	saves.waits()
	answers := holdLock(a.t, a.dsn, "SELECT 1 FROM asks WHERE id = $1 FOR UPDATE", ask)
	saves.release()
	answers.waits()
	answers.dropWaiters()
	answers.release()
	got := <-first
	ends := holdLock(a.t, a.dsn, "UPDATE asks SET deciding_until = now() - interval '1 second' WHERE id = $1 AND deciding_until IS NOT NULL", ask)
	if err := ends.tx.Commit(context.Background()); err != nil {
		a.t.Fatal(err)
	}
	ends.release()
	return got
}

// The agent proposes P, docs-site read with fonts.example.com, then Q, docs-site read alone. Mia applies Q, which moves
// the task to v2, and Ken saves P by hand as v3. Mia's Apply of P is stale: the task runs on Q, which P is not.
func TestAnApplyOfAProposalWhoseTextTheTaskDoesNotRunOnIsStale(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	p, askP := a.proposesDocsAndFonts(tk)
	q := withDocs(t, evidenceSpec)
	if text, isErr := a.propose("45", map[string]any{"why": "Read the docs only", "task_spec": q}); isErr {
		t.Fatalf("the proposal of Q was refused: %s", text)
	}
	i := slices.IndexFunc(a.taskSpecAsks("45"), func(s taskSpecAsk) bool { return s.TaskSpec != nil && s.TaskSpec.Text == q })
	if i < 0 {
		t.Fatal("no ask of Q")
	}
	a.answerAsk("45", a.taskSpecAsks("45")[i].ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: savedEvidence, Base: 2, Text: p, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	a.answerAsk("45", askP.ID, "Apply").has(t, http.StatusConflict, "stale, saved task "+savedEvidence+" moved on to v3")
	if got := a.storedAsk("45", askP.ID); got.Answer != domain.StaleAnswer {
		t.Errorf("the ask of P ended %q, want it stale", got.Answer)
	}
	if _, fonts := hostRule(a.boxPolicy(tk, "45"), "fonts.example.com"); a.loadTask("45").SpecVersion != 2 || fonts {
		t.Errorf("task 45 at v%d with fonts.example.com %v, want it on v2 without it", a.loadTask("45").SpecVersion, fonts)
	}
}

// The first Apply of P lands as v2 and moves the task, its answer is lost, and Ken saves other text as v3. Mia's Apply
// of P after it is recorded applied as v2: the task runs on P, which is what the agent asked for.
func TestAnApplyWhoseEarlierSaveTheDocumentMovedPastIsStillRecorded(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	_, ask := a.proposesDocsAndFonts(tk)
	a.applyAnswerLost("task_specs", "45", ask.ID)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: savedEvidence, Base: 2, Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	a.answerAsk("45", ask.ID, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
	if !a.holdsDocsAndFonts(tk) {
		t.Errorf("task 45 %+v after the second Apply, want it on v2 with docs-site read and fonts.example.com", a.loadTask("45"))
	}
	if line := a.storedAsk("45", ask.ID).AnswerLine(); !strings.Contains(line, "Applied: v2 of saved task") {
		t.Errorf("the agent is told %q, want it told v2 holds its text", line)
	}
}
