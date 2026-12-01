package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// asks keeps the questions a task's agent puts to a person, and moves the task to waiting and back.
type asks struct {
	tokens tokens
	db     *store.Store
	tasks  *task.Service
}

func (a asks) Ask(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	if !a.tokens.verifyTask(id, token) {
		return domain.Ask{}, domain.ErrBadToken
	}
	in.Task = id
	got, err := a.db.AddAsk(ctx, in)
	if err != nil {
		return domain.Ask{}, fmt.Errorf("ask for %s: %w", id, err)
	}
	if got.Answered {
		return got, nil
	}
	if _, err := a.tasks.Asked(ctx, id); err != nil {
		return got, fmt.Errorf("ask for %s: %w", id, err)
	}
	return got, nil
}

func (a asks) List(ctx context.Context, id domain.TaskID) ([]domain.Ask, error) {
	return a.db.Asks(ctx, id) //nolint:wrapcheck // the store names the task
}

// Supersede closes the open asks of the task's dead session, and puts the task back to running when it waited on one.
func (a asks) Supersede(ctx context.Context, id domain.TaskID, token string) error {
	if !a.tokens.verifyTask(id, token) {
		return domain.ErrBadToken
	}
	n, err := a.db.SupersedeAsks(ctx, id)
	if err != nil || n == 0 {
		return err //nolint:wrapcheck // the store names the task
	}
	if _, err := a.tasks.AsksSuperseded(ctx, id); err != nil {
		return fmt.Errorf("supersede the asks of %s: %w", id, err)
	}
	return nil
}

// Answer moves the task first, so an answer to a task that no longer waits is refused and not kept. An ask that is not
// open is refused before that, so its answer cannot move a task that waits on a newer ask.
func (a asks) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person) (domain.Ask, error) {
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the store names the task
	}
	if i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.ID == ask }); i >= 0 && list[i].Superseded {
		return list[i], fmt.Errorf("ask %d of %s: %w: superseded, its agent was relaunched", ask, id, domain.ErrRefused)
	}
	if _, err := a.tasks.Answered(ctx, id, by); err != nil {
		return domain.Ask{}, fmt.Errorf("answer ask %d of %s: %w", ask, id, err)
	}
	return a.db.AnswerAsk(ctx, id, ask, answer, by) //nolint:wrapcheck // the store names the ask
}
