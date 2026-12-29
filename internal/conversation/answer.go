package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// Deliver claims an answered ask's answer, so one caller types it, types it as by, and keeps how that went: due while
// another person holds the keyboard, who types it on letting go, or failed for a person to send again. An answer to a
// task that gave up its slot stays due: its machine types it once the task has a slot again.
func (s *Service) Deliver(ctx context.Context, a domain.Ask, by domain.Person) (domain.Ask, error) {
	t, err := s.d.Tasks.Load(ctx, a.Task)
	if err != nil {
		return a, fmt.Errorf("deliver to task %s: %w", a.Task, err)
	}
	if t.GaveUpSlot() {
		return s.deliverWithSlot(ctx, a)
	}
	claimed, err := s.d.Asks.Claim(ctx, a.Task, a.ID)
	if err != nil {
		return a, fmt.Errorf("claim ask %d: %w", a.ID, err)
	}
	line := a.AnswerLine()
	_, err = s.reach(ctx, a.Task, by, line, func() (bool, error) {
		_, waits, err := s.typeAs(ctx, a.Task, by, line, "")
		if u, ok := errors.AsType[untyped](err); ok && u.woke {
			s.noteUntyped(ctx, a.Task, fmt.Sprintf("The answer to ask %d", a.ID), u)
		}
		return waits != "", err
	})
	if err == nil {
		return claimed, nil
	}
	d, why := domain.AnswerDue, ""
	if seat := SeatHeld(""); errors.As(err, &seat) {
		why = seat.queued()
	} else {
		d, why = domain.AnswerUndelivered, plain(ctx, s.d.Tasks, a.Task, "type an answer", err)
	}
	got, err := s.d.Asks.Deliver(ctx, a.Task, a.ID, d, why)
	if err != nil {
		return a, fmt.Errorf("keep the delivery of ask %d: %w", a.ID, err)
	}
	return got, nil
}

// deliverWithSlot leaves a's answer due for the machine to type, one whose typing failed too, and asks for the slot.
func (s *Service) deliverWithSlot(ctx context.Context, a domain.Ask) (domain.Ask, error) {
	if a.Delivery == domain.AnswerUndelivered {
		var err error
		if a, err = s.d.Asks.Deliver(ctx, a.Task, a.ID, domain.AnswerDue, ""); err != nil {
			return a, fmt.Errorf("keep ask %d due: %w", a.ID, err)
		}
	}
	if _, err := s.d.Act.PersonWantsSlot(ctx, a.Task); err != nil {
		return a, fmt.Errorf("the slot of %s: %w", a.Task, err)
	}
	return a, nil
}

// DeliverInTurn types a's answer as by after the answers given before it that are still due, and reads a back.
func (s *Service) DeliverInTurn(ctx context.Context, a domain.Ask, by domain.Person) (domain.Ask, error) {
	if err := s.deliverDue(ctx, a.Task, by); err != nil {
		return a, err
	}
	list, err := s.d.Asks.List(ctx, a.Task)
	if err != nil {
		return a, fmt.Errorf("asks of %s: %w", a.Task, err)
	}
	if i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.ID == a.ID }); i >= 0 {
		return list[i], nil
	}
	return a, domain.ErrNotFound
}

// Leave takes v from the keyboard, and types the answers due on the task once that freed it.
func (s *Service) Leave(ctx context.Context, id domain.TaskID, v *Viewer) {
	if !s.d.Keyboard.Leave(id, v) || s.d.Asks == nil {
		return
	}
	if err := s.deliverDue(context.WithoutCancel(ctx), id, ""); err != nil {
		slog.WarnContext(ctx, "type the answers due", "task", id, "err", err)
	}
}

// deliverDue types the task's answers still due, in the order they were given, as by. An answer another caller claimed
// first is theirs to type.
func (s *Service) deliverDue(ctx context.Context, id domain.TaskID, by domain.Person) error {
	list, err := s.d.Asks.List(ctx, id)
	if err != nil {
		return fmt.Errorf("asks of %s: %w", id, err)
	}
	list = slices.DeleteFunc(list, func(a domain.Ask) bool { return !a.Answered || a.Delivery != domain.AnswerDue })
	slices.SortStableFunc(list, func(a, b domain.Ask) int { return a.AnsweredAt.Compare(b.AnsweredAt) })
	for _, a := range list {
		if _, err := s.Deliver(ctx, a, by); err != nil && !errors.Is(err, domain.ErrRefused) {
			return err
		}
	}
	return nil
}
