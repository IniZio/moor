package task

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// Reopen puts an ended task whose containers are gone back in the queue, with d, a person's line, held for its start,
// which carries it to the agent after the task's prompt. It is refused for a task that keeps its containers, which takes
// a line into its session, and for one that is not done, failed or unanswered; and, with a *domain.KeyGoneError, when
// the person whose agent key the task runs on has none now. A refused reopen writes nothing.
func (s *Service) Reopen(ctx context.Context, id domain.TaskID, d domain.MessageData) (Outcome, error) {
	return s.apply(ctx, id, byPerson(func(ctx context.Context, e env, t domain.Task) (decision, error) {
		newer, err := s.newerRun(ctx, t)
		if err != nil {
			return decision{}, err
		}
		if !t.ContainersGone(e.now, newer) {
			return decision{}, fmt.Errorf("task %s: %w: a %s task that holds its containers is not reopened", id, domain.ErrRefused, t.State)
		}
		if err := s.starterKey(ctx, t); err != nil {
			return decision{}, err
		}
		next, rows, err := e.move(t, domain.Reopened, "reopened by "+d.Writer())
		if err != nil {
			return decision{}, err
		}
		next.PersonWaits = true
		reopened := row{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseReopened, d.Writer())}}
		return decision{task: next, rows: append(rows, reopened, row{domain.KindMessage, d})}, nil
	}))
}

// starterKey refuses a task whose starter, whose own agent key it runs on, has no value of that key now.
func (s *Service) starterKey(ctx context.Context, t domain.Task) error {
	err := s.ownKey(ctx, t)
	var missing *domain.MissingKeyError
	if errors.As(err, &missing) {
		holder, _ := t.KeyHolder()
		return &domain.KeyGoneError{Holder: holder}
	}
	return err
}
