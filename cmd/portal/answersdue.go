package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

// keyboards tells who holds the keyboard of a task's terminal.
type keyboards interface {
	Holder(id domain.TaskID) (domain.Person, string)
}

// answersDue types, in the order they were given, the answers a task is owed. One not typed is due again, and ends the
// pass so none after it goes first. One behind a person at the keyboard stays due, and is typed when they let go.
func answersDue(db *store.Store, keys keyboards) func(context.Context, domain.TaskID, func(int64, string) error) (int, error) {
	return func(ctx context.Context, id domain.TaskID, send func(int64, string) error) (int, error) {
		list, err := db.Asks(ctx, id)
		if err != nil {
			return 0, fmt.Errorf("answers due to %s: %w", id, err)
		}
		list = slices.DeleteFunc(list, func(a domain.Ask) bool { return !a.Answered || a.Delivery != domain.AnswerDue })
		slices.SortStableFunc(list, func(a, b domain.Ask) int { return a.AnsweredAt.Compare(b.AnsweredAt) })
		for i, a := range list {
			if err := typeDueAnswer(ctx, db, keys, a, send); err != nil {
				return i, err
			}
		}
		return len(list), nil
	}
}

// typeDueAnswer claims a's answer first, so one caller types it, and leaves one another caller claimed.
func typeDueAnswer(ctx context.Context, db *store.Store, keys keyboards, a domain.Ask, send func(int64, string) error) error {
	if held, err := keptBehind(ctx, db, keys, a); held || err != nil {
		return err
	}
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

// keptBehind keeps a's answer due while someone other than who gave it holds the keyboard. It looks again after the
// write, since a keyboard let go before it has typed nothing.
func keptBehind(ctx context.Context, db *store.Store, keys keyboards, a domain.Ask) (bool, error) {
	by, name := keys.Holder(a.Task)
	if by == "" || by == a.By {
		return false, nil
	}
	if _, err := db.DeliverAsk(ctx, a.Task, a.ID, domain.AnswerDue, web.QueuedBehind(name)); err != nil {
		return false, fmt.Errorf("keep the answer of ask %d of %s: %w", a.ID, a.Task, err)
	}
	by, _ = keys.Holder(a.Task)
	return by != "" && by != a.By, nil
}
