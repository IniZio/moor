package task

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// AnswerFailed records that the answer for a version was not posted, and why. While the agent works the task stays
// delivering, and the same publish again reports the delivery it still owes. Once the agent is done the task fails.
func (s *Service) AnswerFailed(ctx context.Context, id domain.TaskID, version int, reason string) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		if t.State != domain.Delivering {
			return decision{}, fmt.Errorf("task %s: %w: an answer is only posted while the task is delivering", id, domain.ErrRefused)
		}
		failed := row{domain.KindError, domain.ErrorData{Text: fmt.Sprintf("the answer for version %d was not posted: %s", version, reason)}}
		over, err := s.agentDone(ctx, e, t)
		if err != nil || !over {
			return decision{task: t, rows: []row{failed}}, err
		}
		d, err := e.run(t, op{signal: domain.DeliveryFailed, reason: "the comment could not be posted: " + reason})
		d.rows = append([]row{failed}, d.rows...)
		return d, err
	})
}

// OwedDelivery reports the delivery of a delivering task whose agent is done, which no publish will make any more.
func (s *Service) OwedDelivery(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, e env, t domain.Task) (decision, error) {
		if t.State != domain.Delivering {
			return decision{task: t}, nil
		}
		over, err := s.agentDone(ctx, e, t)
		if err != nil || !over {
			return decision{task: t}, err
		}
		return s.newestDelivery(ctx, t)
	})
}

// Repost reports the delivery of a task that failed because its answer was not posted. It is refused once a newer run
// of the same work started, whose answer takes the same place.
func (s *Service) Repost(ctx context.Context, id domain.TaskID) (Outcome, error) {
	return s.apply(ctx, id, func(ctx context.Context, _ env, t domain.Task) (decision, error) {
		unposted, err := Unposted(ctx, s.store, t)
		if err != nil {
			return decision{}, err
		}
		newer, err := s.newerRun(ctx, t)
		if err != nil {
			return decision{}, err
		}
		if !unposted || newer {
			return decision{}, fmt.Errorf("task %s: %w: it has no answer left to post", id, domain.ErrRefused)
		}
		return s.newestDelivery(ctx, t)
	})
}

func (s *Service) newestDelivery(ctx context.Context, t domain.Task) (decision, error) {
	versions, err := s.store.Versions(ctx, t.ID)
	if err != nil {
		return decision{}, fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	return decision{task: t, effects: []Effect{{Kind: Deliver, Task: t.ID, Runner: t.Runner, Run: t.Run, Gen: t.Gen, Version: newestMain(versions)}}}, nil
}

type States interface {
	NewestState(ctx context.Context, id domain.TaskID) (domain.EventRow, bool, error)
}

// Unposted tells whether the task failed because its answer was not posted: it is the one failure out of delivering.
func Unposted(ctx context.Context, states States, t domain.Task) (bool, error) {
	if t.State != domain.Failed {
		return false, nil
	}
	r, found, err := states.NewestState(ctx, t.ID)
	if err != nil || !found {
		return false, wrapIf("look for the newest state row of "+string(t.ID), err)
	}
	var d domain.StateData
	if err := json.Unmarshal(r.Data, &d); err != nil {
		return false, fmt.Errorf("read the newest state row of %s: %w", t.ID, err)
	}
	return d.From == domain.Delivering.String(), nil
}

// agentDone tells whether nothing more comes from a delivering task's agent: it stopped, or its time is up, which
// also ends the wait for an agent whose machine is gone.
func (s *Service) agentDone(ctx context.Context, e env, t domain.Task) (bool, error) {
	if !t.Deadline.IsZero() && !e.now.Before(t.Deadline) {
		return true, nil
	}
	return s.agentStopped(ctx, t)
}

// agentStopped tells whether a delivering task's agent was heard to stop since its publish, and not to work again.
func (s *Service) agentStopped(ctx context.Context, t domain.Task) (bool, error) {
	turn, found, err := s.store.NewestNote(ctx, t.ID, domain.PhaseTurn)
	if err != nil || !found {
		return false, wrapIf("look for a turn of "+string(t.ID), err)
	}
	moved, _, err := s.store.NewestState(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("look for the newest state row of %s: %w", t.ID, err)
	}
	working, _, err := s.store.NewestNote(ctx, t.ID, domain.PhaseWorking)
	if err != nil {
		return false, fmt.Errorf("look for the working note of %s: %w", t.ID, err)
	}
	return turn.Seq > max(moved.Seq, working.Seq), nil
}

// noteAgent notes on a delivering task that its agent stopped, or works again, when that is news.
func (s *Service) noteAgent(ctx context.Context, t domain.Task, stopped bool) (decision, error) {
	was, err := s.agentStopped(ctx, t)
	if err != nil || was == stopped {
		return decision{task: t}, err
	}
	if stopped {
		return decision{task: t, rows: []row{sessionOver}}, nil
	}
	return decision{task: t, rows: []row{{domain.KindNote, domain.NoteData{Text: domain.PhaseWorking}}}}, nil
}

var sessionOver = row{domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseTurn, "session ended")}}
