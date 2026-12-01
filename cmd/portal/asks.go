package main

import (
	"context"
	"fmt"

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

// Answer moves the task first, so an answer to a task that no longer waits is refused and not kept.
func (a asks) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person) (domain.Ask, error) {
	if _, err := a.tasks.Answered(ctx, id, by); err != nil {
		return domain.Ask{}, fmt.Errorf("answer ask %d of %s: %w", ask, id, err)
	}
	return a.db.AnswerAsk(ctx, id, ask, answer, by) //nolint:wrapcheck // the store names the ask
}
