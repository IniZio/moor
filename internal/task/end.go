package task

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// simple runs a decision that needs only the task.
func (s *Service) simple(ctx context.Context, id domain.TaskID, fn func(env, domain.Task) (decision, error)) (Outcome, error) {
	return s.apply(ctx, id, func(_ context.Context, e env, t domain.Task) (decision, error) { return fn(e, t) })
}

// End is a person ending a task a person started. It ends as done, with or without a page.
func (s *Service) End(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.PersonEnded, settled: []domain.State{domain.Done}, reason: "ended by person"})
	})
}

// Cancel ends a task that has not finished. It tells the caller which job to stop.
func (s *Service) Cancel(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.Cancel, settled: []domain.State{domain.Cancelled}, reason: "cancelled", effects: stopJob})
	})
}

// TimeLimit fails a running task whose deadline has passed, and ends a waiting one whose ask expired unanswered. Before
// the deadline it changes nothing.
func (s *Service) TimeLimit(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		if (t.State == domain.Running || t.State == domain.Waiting) && (t.Deadline.IsZero() || e.now.Before(t.Deadline)) {
			return decision{task: t}, nil
		}
		if t.State == domain.Waiting {
			return e.run(t, op{signal: domain.AskExpired, settled: []domain.State{domain.Unanswered}, reason: "nobody answered the ask in time"})
		}
		return e.run(t, op{signal: domain.TimeLimit, settled: []domain.State{domain.Failed}, reason: "time limit reached"})
	})
}

// MachineRevoked fails a task whose machine was revoked while it started or ran.
func (s *Service) MachineRevoked(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.simple(ctx, id, func(e env, t domain.Task) (decision, error) {
		return e.run(t, op{signal: domain.RunnerRevoked, settled: []domain.State{domain.Failed}, reason: "machine revoked"})
	})
}

// newerRun asks the store only for a done or failed task, the only kind that keeps containers.
func (s *Service) newerRun(ctx context.Context, t domain.Task) (bool, error) {
	if !t.Ended() {
		return false, nil
	}
	newer, err := s.store.HasNewer(ctx, t)
	return newer, wrapIf("look for a newer run of "+string(t.ID), err)
}

// Released records, once, that the keep window of a done or failed task has ended, so its containers may be
// removed. It is refused before the window ends, for a task whose window has no end, and for a task that is not
// done or failed, such as one a teammate reopened inside its window. The window of a task a newer run of the same
// work followed ends sooner, as domain.Task.KeptUntil says.
func (s *Service) Released(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		newer, err := s.newerRun(ctx, t)
		if err != nil {
			return decision{}, err
		}
		if until := t.KeptUntil(newer); !t.Ended() || until.IsZero() || e.now.Before(until) {
			return decision{}, fmt.Errorf("task %s: %w: no keep window has ended on a %s task", id, domain.ErrRefused, t.State)
		}
		text := domain.NoteText(domain.PhaseReleased, "keep window ended")
		have, err := s.store.HasNote(ctx, id, text)
		if err != nil || have {
			return decision{task: t}, wrapIf("look for the release note of "+string(id), err)
		}
		return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: text}}}}, nil
	})
}

func wrapIf(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// Steer is input into the session. A done task takes it only inside its keep window, and stays done: the agent
// starting a turn reopens it, as Working says, so keys that start none, such as a slash command, leave it done.
func (s *Service) Steer(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		if t.State != domain.Done {
			return e.run(t, op{signal: domain.Steered, settled: []domain.State{domain.Running, domain.Waiting}})
		}
		newer, err := s.newerRun(ctx, t)
		if err != nil {
			return decision{}, err
		}
		if !t.Kept(e.now, newer) {
			return decision{}, fmt.Errorf("task %s: %w: keep window ended", id, domain.ErrRefused)
		}
		return decision{task: t}, nil
	})
}

// working reopens a done task whose agent started a turn inside the keep window, since only a teammate's input starts
// one there. It changes nothing on a task in any other state.
func (s *Service) working(ctx context.Context, e env, t domain.Task, _ Report) (decision, error) {
	if t.State != domain.Done {
		return decision{task: t}, nil
	}
	newer, err := s.newerRun(ctx, t)
	if err != nil || !t.Kept(e.now, newer) {
		return decision{task: t}, err
	}
	return e.run(t, op{signal: domain.Steered, reason: "teammate typed"})
}
