package task

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// byPerson is fn for a person's input to the task: a message, an answer or a reopen. The input gives the task back its one
// slot-back by itself, so it is stored with what fn decides.
func byPerson(fn decide) decide {
	return func(ctx context.Context, e env, t domain.Task) (decision, error) {
		was := t.SelfWake
		t.SelfWake = domain.SelfWakeLeft
		d, err := fn(ctx, e, t)
		if err == nil && was != domain.SelfWakeLeft && d.task.ID == t.ID {
			d.write = true
		}
		return d, err
	}
}
