package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/IniZio/moor/internal/domain"
)

// saveOutcome is err, the outcome of the save of ask's proposed text, as the decision goes on with it, and the version
// that holds that text. A save refused as stale over the state an Apply of ask leaves, as when an earlier Apply saved
// it and its answer was not recorded, saved nothing and is applied as the version that holds the text. A save that ran
// out of time is one plain sentence.
func (a asks) saveOutcome(ctx context.Context, t domain.Task, ask domain.Ask, err error) (int, error) {
	var stale *domain.StaleSettingsError
	switch {
	case err == nil:
		return ask.Spec.Base + 1, nil
	case errors.As(err, &stale):
		if n := a.appliedAs(ctx, t, ask); n > 0 {
			return n, nil
		}
	case !errors.Is(err, domain.ErrRefused) && errors.Is(err, context.DeadlineExceeded):
		slog.WarnContext(ctx, "an Apply's save ran out of time", "task", ask.Task, "ask", ask.ID, "err", err)
		return 0, errSaveUnknown
	}
	return 0, err
}

// appliedAs is the version that holds ask's proposed text in the state an Apply of ask leaves, 0 when the state is not
// that. An Apply that moves a live task leaves it on a version past the base that holds the text, with its grants; any
// other Apply leaves the document past the base holding the text.
func (a asks) appliedAs(ctx context.Context, t domain.Task, ask domain.Ask) int {
	c := ask.Spec
	switch c.Kind() {
	case domain.SettingsKind:
		return a.settingsHold(ctx, *c)
	case domain.SavedTaskKind, domain.TaskSpecKind:
		if movesTask(t, ask) {
			return a.taskHolds(ctx, t, *c)
		}
		return holds(*c)(a.taskSpecs.Current(ctx, c.File))
	case domain.RepoSpecKind:
	}
	return holds(*c)(a.newestRepoSpec(ctx, t))
}

// movesTask tells whether an Apply of ask moves t, as applyTaskSpec does: any task's own spec, and a saved one a live
// task runs from.
func movesTask(t domain.Task, ask domain.Ask) bool {
	return !ask.Taskless() && (t.State.Live() || ask.Spec.Kind() == domain.TaskSpecKind)
}

// holds gives the version n of a document read, when it is past c's base and holds c's text, else 0.
func holds(c domain.SpecChange) func(domain.SettingsVersion, error) int {
	return func(cur domain.SettingsVersion, err error) int {
		if err != nil || cur.N <= c.Base || cur.Text != c.Text {
			return 0
		}
		return cur.N
	}
}

// taskHolds is the version t runs on when it is past c's base, its stored text is c's text, and t holds that text's
// forge grants, else 0. It reads the version t runs on, not the newest: a document saved on since does not undo what t
// holds. Any such version counts, not only base+1: an Apply of the same text from another ask leaves t holding exactly
// what this one asks for.
func (a asks) taskHolds(ctx context.Context, t domain.Task, c domain.SpecChange) int {
	if domain.SpecFileOf(t) != c.File {
		return 0
	}
	text, err := a.taskSpecs.VersionText(ctx, c.File, t.SpecVersion)
	if err != nil || t.SpecVersion <= c.Base || text != c.Text {
		return 0
	}
	spec, err := a.taskSpecs.Own(c.Text)
	if err != nil {
		return 0
	}
	_, changes, err := t.AccessChange(spec.Forge)
	if err != nil || len(changes) > 0 {
		return 0
	}
	return t.SpecVersion
}

// settingsHold is the version of the organisation settings when it is past c's base and holds c's text as a save
// stores it, else 0.
func (a asks) settingsHold(ctx context.Context, c domain.SpecChange) int {
	want, problems, err := a.settings.Stored(c.Text)
	if err != nil || len(problems) > 0 {
		return 0
	}
	c.Text = want
	return holds(c)(a.settings.Current(ctx))
}

// staleSpec keeps an Apply on a spec that moved on past the proposal's base as stale, and refuses it.
func (a asks) staleSpec(ctx context.Context, t domain.Task, ask domain.Ask, stale *domain.StaleSettingsError, by domain.Person) (domain.Ask, error) {
	got, err := a.answerSpec(ctx, t, ask, domain.StaleAnswer, ask.Decided(domain.StaleAnswer, stale.Newest, domain.AppliedReach{}), by)
	if err != nil {
		return got, err
	}
	switch ask.Spec.Kind() {
	case domain.SavedTaskKind, domain.TaskSpecKind:
		return got, fmt.Errorf("ask %d of %s: %w: stale, %s moved on to v%d: %w", ask.ID, ask.Task, domain.ErrRefused, ask.DocNoun(), stale.Newest, stale)
	case domain.SettingsKind:
		return got, fmt.Errorf("ask %d of %s: %w: stale, the organisation settings moved on to v%d: %w", ask.ID, ask.Task, domain.ErrRefused, stale.Newest, stale)
	case domain.RepoSpecKind:
	}
	return got, fmt.Errorf("ask %d of %s: %w: stale, the repository settings moved on to v%d; edit them on the Repositories screen: %w", ask.ID, ask.Task, domain.ErrRefused, stale.Newest, stale)
}
