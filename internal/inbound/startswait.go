package inbound

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// WaitForStarted is caller's wait for the tasks it started. When it started none, or all of them ended, the answer says
// how they came out and caller goes on at once. Otherwise caller waits for them, holding no slot, until its machine
// types that line into its terminal; the answer lists those it waits for.
func (s *Service) WaitForStarted(ctx context.Context, caller domain.Task) (domain.StartsWait, error) {
	if s.d.Callers == nil || s.d.Waits == nil {
		return domain.StartsWait{}, fmt.Errorf("%w: this portal lets no task wait for the tasks it started", domain.ErrRefused)
	}
	started, line, ended, err := startsEnded(ctx, s.d.Callers, caller.ID)
	if err != nil || ended {
		return domain.StartsWait{Line: line}, err
	}
	if _, err := s.d.Waits.WaitForStarted(ctx, caller.ID); err != nil {
		return domain.StartsWait{}, fmt.Errorf("wait for the tasks %s started: %w", caller.ID, err)
	}
	var live []domain.Task
	for _, t := range started {
		if t.State.Live() {
			live = append(live, t)
		}
	}
	return domain.StartsWait{Live: live}, nil
}

// Started reads the tasks a task started and their results.
type Started interface {
	StartedBy(ctx context.Context, parent domain.TaskID) ([]domain.Task, error)
	Versions(ctx context.Context, id domain.TaskID) ([]domain.ResultVersion, error)
}

// StartsEnded is how the tasks task id started came out, as the line typed into its terminal, and whether they have all
// ended.
func StartsEnded(ctx context.Context, c Started, id domain.TaskID) (string, bool, error) {
	_, line, ended, err := startsEnded(ctx, c, id)
	return line, ended, err
}

func startsEnded(ctx context.Context, c Started, id domain.TaskID) ([]domain.Task, string, bool, error) {
	started, err := c.StartedBy(ctx, id)
	if err != nil {
		return nil, "", false, fmt.Errorf("tasks started by %s: %w", id, err)
	}
	results := map[domain.TaskID]domain.ResultVersion{}
	for _, t := range started {
		if t.State.Live() {
			return started, "", false, nil
		}
		vs, err := c.Versions(ctx, t.ID)
		if err != nil {
			return nil, "", false, fmt.Errorf("results of %s: %w", t.ID, err)
		}
		if v, ok := domain.StandingVersion(vs); ok {
			results[t.ID] = v
		}
	}
	line, ended := domain.StartsEndedLine(started, results)
	return started, line, ended, nil
}
