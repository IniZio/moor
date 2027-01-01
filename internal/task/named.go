package task

import (
	"context"
	"fmt"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// NameTask has a thread's agent name its work, number 0 for a new task and another number for the ask that grew or a
// task to open again. It writes the task and a note, and moves the session nowhere.
func (s *Service) NameTask(ctx context.Context, id domain.TaskID, number int, title, ask string) (domain.NamedTask, error) {
	return s.changeNamed(ctx, id, domain.PhaseNamed, func(at time.Time) (domain.NamedTask, error) {
		return s.store.NameTask(ctx, id, number, title, ask, at)
	})
}

// FinishNamedTask has a thread's agent finish a task it named with one line of what it delivered.
func (s *Service) FinishNamedTask(ctx context.Context, id domain.TaskID, number int, result, output string) (domain.NamedTask, error) {
	return s.changeNamed(ctx, id, domain.PhaseNamedDone, func(at time.Time) (domain.NamedTask, error) {
		return s.store.FinishNamedTask(ctx, id, number, result, output, at)
	})
}

// changeNamed checks the session is a thread's and running, writes the task once, then notes it. The write stays out of
// apply, which repeats its decision when it loses a race and would name a new task again.
func (s *Service) changeNamed(ctx context.Context, id domain.TaskID, phase string, write func(at time.Time) (domain.NamedTask, error)) (domain.NamedTask, error) {
	t, err := s.store.Load(ctx, id)
	if err != nil {
		return domain.NamedTask{}, fmt.Errorf("load task %s: %w", id, err)
	}
	switch {
	case !t.InThread:
		return domain.NamedTask{}, fmt.Errorf("%w: naming a task is for a chat thread's agent; this task is not in a thread", domain.ErrRefused)
	case !t.State.HasSession():
		return domain.NamedTask{}, fmt.Errorf("task %s: %w: a task is named while its agent runs, not when it is %s", id, domain.ErrRefused, t.State)
	}
	n, err := write(s.clock.Now())
	if err != nil {
		return domain.NamedTask{}, fmt.Errorf("task %s: %w", id, err)
	}
	note := domain.NoteText(phase, fmt.Sprintf("%d %s", n.Number, n.Title))
	_, err = s.apply(ctx, id, func(_ context.Context, _ env, cur domain.Task) (decision, error) {
		return decision{task: cur, rows: []row{{domain.KindNote, domain.NoteData{Text: note}}}}, nil
	})
	if err != nil {
		return domain.NamedTask{}, fmt.Errorf("note task %d of %s: %w", n.Number, id, err)
	}
	return n, nil
}
