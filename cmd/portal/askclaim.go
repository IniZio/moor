package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// decideWithin bounds the work of one decision on an ask, on every road that decides one: the reads, the save, the
// task's move and GitHub's answer on the trees a grant gains. 30 seconds is ten times reachBound, the bound on an
// Apply's reads of the policy from GitHub, so the reads, the save and the move all fit.
const decideWithin = 30 * time.Second

// decideMargin is how much longer a claim lasts than the work it covers: the release after the bound, and a replica's
// clock a few seconds off another's. A claim of 60 seconds never runs out under a decision that still runs.
const decideMargin = 30 * time.Second

// errDecidingNow refuses a decider that finds another's claim on the ask, at once and never after a wait.
var errDecidingNow = fmt.Errorf("%w: Someone is deciding this now. Try again in a moment", domain.ErrRefused)

// Answer decides ask once, for the run page, the inbox, the person tools and Slack alike. It claims the ask on its own
// row first, and holds no transaction and no connection while the decision runs. A refusal or an error frees the claim,
// so the ask stays open to the next decider; an answer ends it. An ask that is not open goes on to answer, which
// refuses it in its own words.
func (a asks) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	ctx, cancel := context.WithTimeout(ctx, decideWithin)
	defer cancel()
	until, held, err := a.db.ClaimDecision(ctx, id, ask, time.Now(), decideWithin+decideMargin)
	switch {
	case err != nil:
		return domain.Ask{}, err //nolint:wrapcheck // the store names the ask
	case held:
		return domain.Ask{}, errDecidingNow
	case until.IsZero():
		return a.answer(ctx, id, ask, answer, by, sight)
	}
	got, err := a.answer(ctx, id, ask, answer, by, sight)
	if err != nil {
		release, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if rerr := a.db.ReleaseDecision(release, id, ask, until); rerr != nil {
			slog.WarnContext(ctx, "an ask's claim is left to run out", "task", id, "ask", ask, "err", rerr)
		}
	}
	return got, err
}
