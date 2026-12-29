package answer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const (
	// tryFor is how long after its first try a delivery may begin another.
	tryFor     = 70 * time.Second
	firstPause = 2 * time.Second
	// sweepAtOnce caps the deliveries a sweep makes at once, as each may hold a database connection.
	sweepAtOnce = 4
)

// tries is the time a delivery has left to outlast its source being down. The zero value tries once.
type tries struct {
	until time.Time
	pause time.Duration
}

func (r tries) next(err error) (time.Duration, bool) {
	down, ok := errors.AsType[*domain.SourceError](err)
	if !ok || !down.Down {
		return 0, false
	}
	wait := max(r.pause, down.After)
	return wait, !time.Now().Add(wait).After(r.until)
}

// deliver posts the version, and records on the task why when it cannot. One at a time tries for a task in a process,
// and a second leaves it to the first. A try cut short by ctx records nothing, so a sweep makes the delivery later.
func (s *Service) deliver(ctx context.Context, fx task.Effect) error {
	if _, busy := s.trying.LoadOrStore(fx.Task, true); busy {
		return nil
	}
	defer s.trying.Delete(fx.Task)
	err := s.outlast(ctx, fx)
	if err == nil || ctx.Err() != nil {
		return err
	}
	if _, recErr := s.d.Tasks.AnswerFailed(ctx, fx.Task, fx.Version, domain.SourceReason(err)); recErr != nil {
		err = errors.Join(err, fmt.Errorf("record the failure: %w", recErr))
	}
	return fmt.Errorf("answer task %s version %d: %w", fx.Task, fx.Version, err)
}

func (s *Service) outlast(ctx context.Context, fx task.Effect) error {
	left := tries{until: time.Now().Add(tryFor), pause: firstPause}
	var pics stored
	for {
		err := s.post(ctx, fx, left, &pics)
		wait, again := left.next(err)
		if !again {
			return err
		}
		slog.Warn("try the answer again", "task", fx.Task, "in", wait, "error", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("answer task %s: %w", fx.Task, ctx.Err())
		case <-time.After(wait):
		}
		left.pause *= 2
	}
}

type Owing interface {
	DeliveringTasks(ctx context.Context) ([]domain.TaskID, error)
}

// Sweep makes each delivery that no publish will make any more, and ends the task when it cannot. The tasks say which
// those are, so a portal that stopped amid a delivery leaves it to the next sweep of any replica.
func (s *Service) Sweep(ctx context.Context, owing Owing) error {
	ids, err := owing.DeliveringTasks(ctx)
	if err != nil {
		return fmt.Errorf("list the tasks that owe a delivery: %w", err)
	}
	var all sync.WaitGroup
	slots := make(chan struct{}, sweepAtOnce)
	for _, id := range ids {
		slots <- struct{}{}
		all.Go(func() {
			defer func() { <-slots }()
			if err := s.settle(ctx, id); err != nil && ctx.Err() == nil {
				slog.Warn("make an owed delivery", "task", id, "error", err)
			}
		})
	}
	all.Wait()
	return nil
}

func (s *Service) settle(ctx context.Context, id domain.TaskID) error {
	out, err := s.d.Tasks.OwedDelivery(ctx, id)
	if err != nil {
		return fmt.Errorf("read what it owes: %w", err)
	}
	for _, fx := range out.Effects {
		if err := s.deliver(ctx, fx); err != nil {
			return err
		}
	}
	return nil
}

// Repost posts the stored result of a task that failed because it could not be posted, once, as a person waits on it.
func (s *Service) Repost(ctx context.Context, id domain.TaskID) (task.Outcome, error) {
	out, err := s.d.Tasks.Repost(ctx, id)
	if err != nil {
		return out, fmt.Errorf("post again: %w", err)
	}
	for _, fx := range out.Effects {
		if err := s.post(context.WithoutCancel(ctx), fx, tries{}, &stored{}); err != nil {
			return out, err
		}
	}
	return out, nil
}
