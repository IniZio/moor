package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// decideSavedTask applies or drops a proposal of a saved task that has no task; no agent waits on it.
func (a asks) decideSavedTask(ctx context.Context, ask domain.Ask, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	save := func(ctx context.Context) (afterSave, error) { return a.saveProposedSpec(ctx, ask, by, sight) }
	return a.decideTaskless(ctx, ask, answer, by, save, refusalWords{"saved task " + ask.Spec.File, "the saved task now refuses"})
}

// refusalWords name the document a refusal is about: moved is the one that moved on past the base, and refuses says
// what refuses the text.
type refusalWords struct{ moved, refuses string }

// refused is the refusal of an Apply whose text a check now refuses.
func (w refusalWords) refused(invalid *domain.InvalidSettingsError) error {
	return fmt.Errorf("%w: %s the proposed text: %s", domain.ErrRefused, w.refuses, problemsLine(invalid.Problems))
}

// decideTaskless applies a proposal that has no task with save, or drops it. A save over a document that moved on past
// the base ends the ask stale. A save a check refuses leaves the ask open with the problems.
func (a asks) decideTaskless(ctx context.Context, ask domain.Ask, answer string, by domain.Person, save func(context.Context) (afterSave, error), words refusalWords) (domain.Ask, error) {
	if answer != domain.ApplyAnswer {
		return a.answerAsk(ctx, "", ask.ID, answer, "", by)
	}
	w, err := a.sealed(ctx)
	if err != nil {
		return ask, err
	}
	saving, cancel := context.WithTimeout(w, saveWithin)
	tell, err := save(saving)
	err = a.saveOutcome(saving, domain.Task{}, ask, err)
	cancel()
	var stale *domain.StaleSettingsError
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &stale):
		got, keepErr := a.answerAsk(ctx, "", ask.ID, domain.StaleAnswer, "", by)
		return got, errors.Join(keepErr, fmt.Errorf("ask %d: %w: stale, %s moved on to v%d: %w", ask.ID, domain.ErrRefused, words.moved, stale.Newest, stale))
	case errors.As(err, &invalid):
		return ask, words.refused(invalid)
	case err != nil:
		return ask, err
	}
	got, err := a.answerAsk(ctx, "", ask.ID, answer, "", by)
	if err != nil {
		return got, unrecorded(ctx, ask, fmt.Sprintf("saved as v%d", ask.Spec.Base+1), err)
	}
	after, stop := afterAnswer(ctx)
	defer stop()
	tell(after)
	return got, nil
}
