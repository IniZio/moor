package task

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// WaitForStarted moves a running task whose agent waits for the tasks it started to waiting for them. It then holds no
// slot and its Boxes stop, until StartsEnded moves it back. A repeat while it waits changes nothing; a task waiting for
// a person is refused.
func (s *Service) WaitForStarted(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		if t.WaitsForStarted() {
			return decision{task: t}, nil
		}
		t.Awaits = domain.AwaitsStarted
		return e.run(t, op{signal: domain.WaitStarted, reason: "waiting for the tasks it started"})
	})
}

// startsEnded moves a task that waited for the tasks it started back to running, once they all ended and its machine
// gave it a slot again. A task waiting for anything else is refused.
func (e env) startsEnded(t domain.Task, _ Report) (decision, error) {
	if !t.WaitsForStarted() {
		return decision{}, fmt.Errorf("task %s: %w: a %s task does not wait for the tasks it started", t.ID, domain.ErrRefused, t.State)
	}
	return e.run(t, op{signal: domain.StartsEnded, reason: "the tasks it started have ended"})
}
