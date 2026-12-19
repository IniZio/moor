package web

import (
	"context"
	"log/slog"

	"github.com/IniZio/moor/internal/domain"
)

// markAsked tells each listed task that waits on an open ask whether the viewer is among those the ask was sent to,
// which the row says as "Needs you" and anyone else as "Waiting". It reads the open asks of all the tasks at once.
func (s *server) markAsked(ctx context.Context, items []domain.TaskListing, rows []rowView) {
	var waiting []domain.Task
	for _, it := range items {
		if it.Task.State == domain.Waiting {
			waiting = append(waiting, it.Task)
		}
	}
	if s.deps.Notify == nil || len(waiting) == 0 {
		return
	}
	asked, err := s.askedAmong(ctx, waiting)
	if err != nil {
		slog.WarnContext(ctx, "read who the open asks of the listed tasks went to", "err", err)
		return
	}
	for i, it := range items {
		rows[i].Asked = asked[it.Task.ID]
	}
}

func (s *server) askedAmong(ctx context.Context, waiting []domain.Task) (map[domain.TaskID]bool, error) {
	ids := make([]domain.TaskID, len(waiting))
	for i, t := range waiting {
		ids[i] = t.ID
	}
	asks, err := s.deps.Notify.OpenAsks(ctx, ids)
	if err != nil || len(asks) == 0 {
		return nil, err //nolint:wrapcheck // the store names it
	}
	aud, _, err := s.audience(ctx, waiting)
	if err != nil {
		return nil, err
	}
	return askedTasks(asks, waiting, aud, personOf(ctx)), nil
}

// askedTasks is the tasks among tasks with an open ask in asks that went to viewer.
func askedTasks(asks []domain.Ask, tasks []domain.Task, aud askAudience, viewer domain.Person) map[domain.TaskID]bool {
	byID := map[domain.TaskID]domain.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	out := map[domain.TaskID]bool{}
	for _, a := range asks {
		if t, ok := byID[a.Task]; ok && !out[t.ID] && a.Open() && aud.AskTo(t, a).Names(viewer) {
			out[t.ID] = true
		}
	}
	return out
}

// markPrompt says on the task page that the agent waits at a terminal prompt for the viewer, the one it reaches.
func (v *runView) markPrompt(t domain.Task, me domain.Person) {
	if v.WaitsFor != nil && v.WaitsFor.Kind == domain.WaitPerson && domain.PromptReaches(t, me) {
		v.Row.Wait, v.Facts.State = waitShort[domain.WaitPerson], "Needs you"
	}
}

// markAsked says on the task page that the viewer is among those an open question went to.
func (v *runView) markAsked() {
	for _, a := range v.Asks {
		if a.ToMe && (a.State == askOpen || a.State == askSpec) {
			v.Row.Asked, v.Facts.State = true, "Needs you"
			return
		}
	}
}
