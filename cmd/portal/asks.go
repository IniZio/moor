package main

import (
	"context"
	"errors"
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
	home   proposer
}

func newAsks(cfg config, db *store.Store, tasks *task.Service, specs homeSource, hub *githubApp) asks {
	return asks{newTokens(cfg.secretKey), db, tasks, homeProposer(specs, hub)}
}

func (a asks) Ask(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error) {
	if !a.tokens.verifyTask(id, token) {
		return domain.Ask{}, domain.ErrBadToken
	}
	in.Task = id
	known, err := a.known(ctx, id, in.Key)
	if err != nil {
		return domain.Ask{}, err
	}
	got, err := a.db.AddAsk(ctx, in)
	if err != nil {
		return domain.Ask{}, fmt.Errorf("ask for %s: %w", id, err)
	}
	if !known {
		if err := a.record(ctx, id, got, domain.AskCreated); err != nil {
			return got, err
		}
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
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return err //nolint:wrapcheck // the store names the task
	}
	n, err := a.db.SupersedeAsks(ctx, id)
	if err != nil || n == 0 {
		return err //nolint:wrapcheck // the store names the task
	}
	if err := a.recordSuperseded(ctx, id, list); err != nil {
		return err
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
	i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.ID == ask })
	switch {
	case i >= 0 && list[i].Superseded:
		return list[i], fmt.Errorf("ask %d of %s: %w: superseded, its agent was relaunched", ask, id, domain.ErrRefused)
	case i >= 0 && list[i].Revert():
		return a.settle(ctx, list[i], answer, by)
	case i >= 0 && list[i].Kind == domain.AskPropose:
		return list[i], fmt.Errorf("ask %d of %s: %w: a proposed change is merged or dropped on its page, %s", ask, id, domain.ErrRefused, list[i].Change)
	}
	if _, err := a.tasks.Answered(ctx, id, by); err != nil {
		return domain.Ask{}, fmt.Errorf("answer ask %d of %s: %w", ask, id, err)
	}
	got, err := a.db.AnswerAsk(ctx, id, ask, answer, by)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the ask
	}
	return got, a.record(ctx, id, got, domain.AskAnswered)
}

// recordSuperseded records the asks of list that the supersede just closed, the open ones but for a proposal.
func (a asks) recordSuperseded(ctx context.Context, id domain.TaskID, list []domain.Ask) error {
	for _, x := range list {
		if !x.Answered && !x.Superseded && x.Kind != domain.AskPropose {
			if err := a.record(ctx, id, x, domain.AskSuperseded); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a asks) record(ctx context.Context, id domain.TaskID, ask domain.Ask, ev domain.AskEvent) error {
	if _, err := a.tasks.RecordAsk(ctx, id, domain.AskDataOf(ask, ev)); err != nil {
		return fmt.Errorf("record ask %d of %s: %w", ask.ID, id, err)
	}
	return nil
}

// known says whether the task already has the ask of this key, which a repeated call finds again.
func (a asks) known(ctx context.Context, id domain.TaskID, key string) (bool, error) {
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return false, err //nolint:wrapcheck // the store names the task
	}
	return slices.ContainsFunc(list, func(x domain.Ask) bool { return x.Key == key }), nil
}

// Propose opens the change once per key, and keeps it as an ask the task never waits on.
func (a asks) Propose(ctx context.Context, id domain.TaskID, token string, in domain.Ask, files []domain.ProposedFile) (domain.Ask, error) {
	if !a.tokens.verifyTask(id, token) {
		return domain.Ask{}, domain.ErrBadToken
	}
	list, err := a.db.Asks(ctx, id)
	if err != nil {
		return domain.Ask{}, err //nolint:wrapcheck // the store names the task
	}
	if i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.Key == in.Key }); i >= 0 {
		return list[i], nil
	}
	if a.home == nil {
		return domain.Ask{}, fmt.Errorf("%w: the team home is not on a forge, so it takes no proposed change", domain.ErrRefused)
	}
	t, err := a.db.Load(ctx, id)
	if err != nil {
		return domain.Ask{}, fmt.Errorf("propose a change for %s: %w", id, err)
	}
	in.Task = id
	in.Branch, in.Change, err = a.home.propose(ctx, t, in, files)
	if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrPushRefused) {
		return domain.Ask{}, fmt.Errorf("%w: %w", domain.ErrRefused, err)
	}
	if err != nil {
		return domain.Ask{}, fmt.Errorf("propose a change for %s: %w", id, err)
	}
	return a.raise(ctx, in)
}

// raise keeps a proposal on its task, once per key, and puts it on the task's stream.
func (a asks) raise(ctx context.Context, in domain.Ask) (domain.Ask, error) {
	got, err := a.db.AddAsk(ctx, in)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the task
	}
	return got, a.record(ctx, in.Task, got, domain.AskCreated)
}

// settle merges or deletes a held-out revert's branch as answered, then keeps the answer. The task waits on nothing,
// so it does not move.
func (a asks) settle(ctx context.Context, ask domain.Ask, answer string, by domain.Person) (domain.Ask, error) {
	merge := answer == domain.RevertAnswer
	switch {
	case ask.Answered:
		return ask, fmt.Errorf("ask %d of %s: %w: answered already", ask.ID, ask.Task, domain.ErrRefused)
	case !merge && answer != domain.KeepAnswer:
		return ask, fmt.Errorf("ask %d of %s: %w: answer %s or %s", ask.ID, ask.Task, domain.ErrRefused, domain.RevertAnswer, domain.KeepAnswer)
	case a.home == nil:
		return ask, fmt.Errorf("%w: the team home is not on a forge, so it has no revert to merge", domain.ErrRefused)
	}
	err := a.home.settle(ctx, ask.Branch, merge)
	if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrPushRefused) {
		return ask, fmt.Errorf("%w: %w", domain.ErrRefused, err)
	}
	if err != nil {
		return ask, fmt.Errorf("settle ask %d of %s: %w", ask.ID, ask.Task, err)
	}
	got, err := a.db.AnswerAsk(ctx, ask.Task, ask.ID, answer, by)
	if err != nil {
		return got, err //nolint:wrapcheck // the store names the ask
	}
	return got, a.record(ctx, ask.Task, got, domain.AskAnswered)
}
