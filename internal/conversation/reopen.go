package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Reopen starts an ended task whose containers are gone again, with text held as by's line for the start, which types it
// to the agent after the task's prompt. It says whether it did. A task that has not ended, or that still holds its
// containers, is left as it is for Say. It is refused while someone else holds the keyboard, and with a
// *domain.KeyGoneError when the task's starter has no agent key now.
func (s *Service) Reopen(ctx context.Context, id domain.TaskID, by domain.Person, text string) (task.Outcome, bool, error) {
	t, err := s.d.Tasks.Load(ctx, id)
	if err != nil || !t.Ended() {
		return task.Outcome{Task: t}, false, nil
	}
	if err := s.seatFree(id, by); err != nil {
		return task.Outcome{Task: t}, false, err
	}
	d := domain.MessageData{Role: domain.RolePerson, By: by, Text: text, Source: domain.SourceTyped, ID: newLineID(), Held: domain.HeldStart}
	out, err := s.d.Act.Reopen(ctx, id, d)
	switch {
	case errors.Is(err, domain.ErrRefused):
		return out, false, nil
	case err != nil:
		return out, false, fmt.Errorf("reopen %s: %w", id, err)
	}
	return out, true, nil
}
