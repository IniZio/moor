package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// answersDue types, in the order they were given, the answers a task is owed. One not typed is due again, and ends the
// pass so none after it goes first.
func answersDue(db *store.Store) func(context.Context, domain.TaskID, func(int64, string) error) (int, error) {
	return func(ctx context.Context, id domain.TaskID, send func(int64, string) error) (int, error) {
		list, err := db.Asks(ctx, id)
		if err != nil {
			return 0, fmt.Errorf("answers due to %s: %w", id, err)
		}
		list = slices.DeleteFunc(list, func(a domain.Ask) bool { return !a.Answered || a.Delivery != domain.AnswerDue })
		slices.SortStableFunc(list, func(a, b domain.Ask) int { return a.AnsweredAt.Compare(b.AnsweredAt) })
		for i, a := range list {
			if err := typeDueAnswer(ctx, db, a, send); err != nil {
				return i, err
			}
		}
		return len(list), nil
	}
}

// typeDueAnswer claims a's answer first, so one caller types it, and leaves one another caller claimed.
func typeDueAnswer(ctx context.Context, db *store.Store, a domain.Ask, send func(int64, string) error) error {
	_, err := db.ClaimAsk(ctx, a.Task, a.ID)
	if errors.Is(err, domain.ErrRefused) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("answers due to %s: %w", a.Task, err)
	}
	if err := send(a.ID, a.AnswerLine()); err != nil {
		_, kept := db.DeliverAsk(context.WithoutCancel(ctx), a.Task, a.ID, domain.AnswerDue, "")
		return fmt.Errorf("type the answer of ask %d of %s: %w", a.ID, a.Task, errors.Join(err, kept))
	}
	return nil
}
