package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/IniZio/moor/internal/domain"
)

// saveOutcome is err, the outcome of the save of ask's proposed text, as the decision goes on with it. A save refused
// as stale over a document that holds that text already, as when an earlier Apply saved it and its answer was not
// recorded, saved nothing and is applied: nil. A save that ran out of time is one plain sentence.
func (a asks) saveOutcome(ctx context.Context, t domain.Task, ask domain.Ask, err error) error {
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale) && a.holdsProposed(ctx, t, ask):
		return nil
	case err != nil && !errors.Is(err, domain.ErrRefused) && errors.Is(err, context.DeadlineExceeded):
		slog.WarnContext(ctx, "an Apply's save ran out of time", "task", ask.Task, "ask", ask.ID, "err", err)
		return errSaveUnknown
	}
	return err
}

// holdsProposed tells whether the document ask proposes a change of is past ask's base and holds its proposed text now,
// and a task the Apply moves is on the version that Apply makes, with the grants it gives.
func (a asks) holdsProposed(ctx context.Context, t domain.Task, ask domain.Ask) bool {
	c := ask.Spec
	var cur domain.SettingsVersion
	var err error
	switch c.Kind() {
	case domain.SettingsKind:
		return a.settingsHold(ctx, *c)
	case domain.SavedTaskKind, domain.TaskSpecKind:
		if !a.taskMoved(t, ask) {
			return false
		}
		cur, err = a.taskSpecs.Current(ctx, c.File)
	case domain.RepoSpecKind:
		cur, err = a.newestRepoSpec(ctx, t)
	}
	return err == nil && cur.N > c.Base && cur.Text == c.Text
}

// taskMoved tells whether t, when an Apply of ask moves it as applyTaskSpec does, is on the version after ask's base and
// holds the forge grants of its proposed text. A save by hand moves no task, so the document alone does not say so.
func (a asks) taskMoved(t domain.Task, ask domain.Ask) bool {
	c := ask.Spec
	if ask.Taskless() || (!t.State.Live() && c.Kind() != domain.TaskSpecKind) {
		return true
	}
	spec, err := a.taskSpecs.Own(c.Text)
	if err != nil || t.SpecVersion != c.Base+1 {
		return false
	}
	_, changes, err := t.AccessChange(spec.Forge)
	return err == nil && len(changes) == 0
}

// settingsHold tells whether the organisation settings are past c's base and hold c's text as a save stores it.
func (a asks) settingsHold(ctx context.Context, c domain.SpecChange) bool {
	want, problems, err := a.settings.Stored(c.Text)
	if err != nil || len(problems) > 0 {
		return false
	}
	cur, err := a.settings.Current(ctx)
	return err == nil && cur.N > c.Base && cur.Text == want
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
