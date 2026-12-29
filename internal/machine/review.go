package machine

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// reviews types the review prompt into the session of each running task on this machine whose first version waits
// for it. Only the replica that holds the machine's link does, and the task service hands the turn to one caller,
// so a second replica, a restart or the next tick finds it taken.
func (h *holding) reviews(ctx context.Context) error {
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		return fmt.Errorf("tasks on the machine: %w", err)
	}
	var errs []error
	for _, t := range on {
		if t.State == domain.Running && t.ReviewPrompt != "" {
			errs = append(errs, h.review(ctx, t))
		}
	}
	return errors.Join(errs...)
}

// reviewTurn claims what the task's review prompt is owed. An agent on a turn gets it once the turn ends: typed before,
// it may join that turn or be lost, and nothing tells which. After a turn's end, a new one shows the agent took it. A
// session that tells no turns gets it at once, unchecked.
func (h *holding) reviewTurn(ctx context.Context, t domain.Task) (task.Outcome, error) {
	state := h.sessionState(t)
	between := state == wire.SessionDone || state == wire.SessionIdle || state == wire.SessionError
	if !between && state != wire.SessionLive {
		return task.Outcome{}, nil
	}
	out, err := h.c.cfg.Tasks.ReviewTurn(ctx, t.ID)
	if err == nil && len(out.Effects) == 0 && between {
		out, err = h.c.cfg.Tasks.ReviewAgain(ctx, t.ID)
	}
	if err != nil {
		return out, fmt.Errorf("claim the review turn of %s: %w", t.ID, err)
	}
	return out, nil
}

func (h *holding) heardSession(l wire.TaskWatchLine) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions == nil {
		h.sessions = map[domain.TaskID]wire.TaskWatchLine{}
	}
	h.sessions[domain.TaskID(l.Task)] = l
}

func (h *holding) sessionState(t domain.Task) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if l := h.sessions[t.ID]; l.Run == t.Run {
		return l.State
	}
	return ""
}

func (h *holding) review(ctx context.Context, t domain.Task) error {
	out, err := h.reviewTurn(ctx, t)
	if err != nil {
		return err
	}
	for _, fx := range out.Effects {
		if fx.Kind != task.SendReviewTurn {
			continue
		}
		if _, err := h.typeReview(ctx, t); err != nil {
			if _, recErr := h.c.cfg.Tasks.ReviewFailed(ctx, t.ID, err.Error()); recErr != nil {
				err = errors.Join(err, fmt.Errorf("record the failure: %w", recErr))
			}
			return fmt.Errorf("type the review prompt of %s: %w", t.ID, err)
		}
	}
	return nil
}

// typeReview types the review prompt with replyWait as its deadline, as the tick waits on it.
func (h *holding) typeReview(ctx context.Context, t domain.Task) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, replyWait)
	defer cancel()
	waits, err := h.c.Type(ctx, t.ID, domain.ReviewLine(t.ReviewPrompt), "")
	return waits != "", err
}
