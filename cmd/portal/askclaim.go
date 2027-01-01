package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/taskspec"
)

// A decision on an ask has two parts. Before its first write (the reads, the checks and GitHub's answer on the trees a
// grant gains) it runs under decideWithin and the caller's context, and a refusal, an error or the bound leaves nothing
// written and frees the claim. From the first write of the save until the answer is recorded, each write runs on a
// context that neither the bound nor the caller going away cancels, under its own limit: the save, the read of what the
// run reaches after it (reachBound, a deadline set before the save), the save of the access an Allow adds to prompts,
// and the answer. Work the answer does not need runs after it is recorded.
const (
	decideWithin  = 30 * time.Second
	saveWithin    = 8 * time.Second
	promptsWithin = 4 * time.Second
	// answerWithin is the least time the answer's write has; within a claim it has what is left of the claim when that
	// is more.
	answerWithin = 5 * time.Second
	// commitWithin is the most the writes from the save to the answer take: 8 + 3 + 4 + 5 = 20 seconds.
	commitWithin = saveWithin + reachBound + promptsWithin + answerWithin
	// decideMargin is what is left of a claim once the writes of a decision that began them as late as its claim
	// allows have ended.
	decideMargin = 10 * time.Second
	// decideLease is how long a claim lasts on the database's clock: 30 + 20 + 10 = 60 seconds. Before its first write
	// a decision checks that its claim has commitWithin+decideMargin left, so its writes end decideMargin before the
	// claim does, however far the replica's clock is from the database's.
	decideLease = decideWithin + commitWithin + decideMargin
	// afterWithin bounds the work after the answer is recorded: the task's stream and move, and the held-out run of a
	// saved spec's new version.
	afterWithin = 30 * time.Second
)

// askLimits are the bounds of a decision's save, of its answer's write and of its read of what the run reaches, each its
// constant when zero. A test that waits one out sets it short, and the leases stay as the constants make them.
type askLimits struct{ save, answer, reach time.Duration }

func (l askLimits) saving() time.Duration    { return cmp.Or(l.save, saveWithin) }
func (l askLimits) answering() time.Duration { return cmp.Or(l.answer, answerWithin) }
func (l askLimits) reaching() time.Duration  { return cmp.Or(l.reach, reachBound) }

// errDecidingNow refuses a decider that finds another's claim on the ask, at once and never after a wait.
var errDecidingNow = domain.ErrDecidingNow

// errTooSlow refuses a decision that ran out of time before its first write: nothing changed.
var errTooSlow = fmt.Errorf("%w: This took too long, so nothing changed. Try again", domain.ErrRefused)

// saveUnknownLine is what a person hears of a save that ran out of time: it may or may not have landed. An Apply after
// it saves a change that did not land, and is refused as stale over one that did.
const saveUnknownLine = "Saving took too long and may not have finished, so Apply again, and if that says stale, the change is probably saved already"

// errSaveUnknown refuses a decision whose save ran out of time, so whether it saved is not known.
var errSaveUnknown = fmt.Errorf("%w: %s", domain.ErrRefused, saveUnknownLine)

// errUnrecorded is the one state a person must hear of: a change saved whose answer is not recorded.
var errUnrecorded = fmt.Errorf("%w", domain.ErrRefused)

// Answer decides ask once, for the run page, the inbox, the person tools and Slack alike. It claims the ask on its own
// row first, and holds no transaction and no connection while the decision runs. A refusal or an error before the
// save frees the claim, so the ask stays open to the next decider; an answer ends it. An ask that is not open goes on
// to answer, which refuses it in its own words.
func (a asks) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	bound, cancel := context.WithTimeout(ctx, decideWithin)
	defer cancel()
	claim, held, err := a.db.ClaimDecision(bound, id, ask, decideLease)
	switch {
	case err != nil:
		return domain.Ask{}, tooSlow(bound, err)
	case held:
		return domain.Ask{}, errDecidingNow
	}
	a.claim = claim
	got, err := a.answer(bound, id, ask, answer, by, sight)
	if err != nil && !claim.Until.IsZero() && !errors.Is(err, errUnrecorded) {
		release, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if rerr := a.db.ReleaseDecision(release, claim); rerr != nil {
			slog.WarnContext(ctx, "an ask's claim is left to run out", "task", id, "ask", ask, "err", rerr)
		}
	}
	return got, tooSlow(bound, err)
}

// tooSlow is err in one plain sentence when the bound ran out before the first write, else err.
func tooSlow(bound context.Context, err error) error {
	if err != nil && !errors.Is(err, domain.ErrRefused) && errors.Is(err, context.DeadlineExceeded) && bound.Err() != nil {
		return errTooSlow
	}
	return err
}

// sealed checks, before a decision's first write, that its claim lasts through every write up to its answer, and gives
// the context those writes run on, which neither the bound nor the caller cancels. A decision outside a claim, on an
// ask that is not open, checks nothing.
func (a asks) sealed(ctx context.Context) (context.Context, error) {
	if !a.claim.Until.IsZero() {
		holds, err := a.db.HoldsDecision(ctx, a.claim, commitWithin+decideMargin)
		if err != nil {
			return nil, err //nolint:wrapcheck // the store names the ask
		}
		if !holds {
			return nil, errTooSlow
		}
	}
	return context.WithoutCancel(ctx), nil
}

// answerWriteError is a failure of the write that records an answer, worded as the store words it.
type answerWriteError struct{ error }

func (e answerWriteError) Unwrap() error { return e.error }

// answerAsk records answer on the ask, under the decider's claim when it holds one, on a write of its own limit: what
// is left of the claim, and never less than answerWithin. The store refuses a write once the claim ran out.
func (a asks) answerAsk(ctx context.Context, task domain.TaskID, id int64, answer, decision string, by domain.Person) (domain.Ask, error) {
	w, cancel := context.WithTimeout(context.WithoutCancel(ctx), max(a.limits.answering(), time.Until(a.claim.Ends)))
	defer cancel()
	var got domain.Ask
	var err error
	if a.claim.Until.IsZero() {
		got, err = a.db.AnswerAsk(w, task, id, answer, decision, by)
	} else {
		got, err = a.db.AnswerHeld(w, a.claim, answer, decision, by)
	}
	if err != nil {
		return got, answerWriteError{err}
	}
	return got, nil
}

// afterAnswer is the context of the work after an answer is recorded: the caller going away does not cancel it.
func afterAnswer(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), afterWithin)
}

// unrecorded is err, a failure after the change was saved, as the error the log keeps and the sentence the person reads.
// A failure of anything else than the answer's write is err itself.
func unrecorded(ctx context.Context, ask domain.Ask, saved string, err error) error {
	if !errors.As(err, new(answerWriteError)) {
		return err
	}
	slog.ErrorContext(ctx, "a decision saved its change but its answer is not recorded", "task", ask.Task, "ask", ask.ID, "saved", saved, "err", err)
	return fmt.Errorf("%w: the change was %s, but the answer was not recorded. Reload the page to see the proposal as it stands", errUnrecorded, saved)
}

// afterSave is what a save tells once its answer is recorded: the held-out run of a saved spec's new version. Its failure is
// logged where SpecSaved logs it, and never leaves the ask open.
type afterSave func(context.Context)

func tellNothing(context.Context) {}

// saveApplied saves the proposal ask of t as the version after its base, each kind to its own document, under its own
// limit, and gives what the save tells once the answer is recorded.
func (a asks) saveApplied(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person, sight domain.Sight) (afterSave, error) {
	ctx, cancel := context.WithTimeout(ctx, a.limits.saving())
	defer cancel()
	tell, err := a.saveKind(ctx, t, ask, by, sight)
	return tell, saveOutcome(ctx, ask, err)
}

// saveOutcome is err, the outcome of the save of ask's proposed text, as the decision goes on with it. A save that ran
// out of time may or may not have landed, and is one plain sentence.
func saveOutcome(ctx context.Context, ask domain.Ask, err error) error {
	if err == nil || errors.Is(err, domain.ErrRefused) || !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	slog.WarnContext(ctx, "an Apply's save ran out of time", "task", ask.Task, "ask", ask.ID, "err", err)
	return errSaveUnknown
}

func (a asks) saveKind(ctx context.Context, t domain.Task, ask domain.Ask, by domain.Person, sight domain.Sight) (afterSave, error) {
	switch ask.Spec.Kind() {
	case domain.SavedTaskKind, domain.TaskSpecKind:
		return a.applyTaskSpec(ctx, t, ask, by, sight)
	case domain.SettingsKind:
		return tellNothing, a.applySettings(ctx, ask, by)
	case domain.BoxKind:
		return tellNothing, fmt.Errorf("%w: only the Box's maker applies a change of its lines", domain.ErrRefused)
	case domain.RepoSpecKind:
	}
	return tellNothing, a.applySpec(ctx, t, ask, by)
}

// decisionLine is the sentence the agent is told of an Apply of ask on t once the version is saved: what its run
// reaches now, or how adding the access to prompts here went.
func (a asks) decisionLine(ctx context.Context, t domain.Task, ask domain.Ask, answer string, reach func(context.Context) domain.AppliedReach, by domain.Person) string {
	if answer != domain.AllowPromptsAnswer {
		return ask.Decided(answer, ask.Spec.Base+1, reach(ctx))
	}
	ctx, cancel := context.WithTimeout(ctx, promptsWithin)
	defer cancel()
	return a.allowPrompts(ctx, t, ask, by)
}

func newAsks(cfg config, db *store.Store, tasks *task.Service, home proposer, repoSpecs *repospec.Service, trees func(context.Context, domain.Task) (func(string) bool, error)) asks {
	return asks{newTokens(cfg.secretKey), db, tasks, home, repoSpecs, cfg.askExpiry, taskspec.New(db, taskSpecParser{}, systemClock{}), nil, trees, nil, nil, nil, store.DecisionClaim{}, cfg.home.repo, linkReach{}, nil, nil, cfg.askLimits, boxSpecs{}}
}
