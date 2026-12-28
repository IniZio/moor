package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// factsOf reads what a thread's line says of t besides the task: how many queued tasks go before it, and its model host's
// usage limit. A fact that cannot be read is left out of the line, and the line still says where the task is.
func (s *slackStatus) factsOf(ctx context.Context, t domain.Task) domain.ThreadFacts {
	f := domain.ThreadFacts{Now: s.clock()}
	switch t.State {
	case domain.Queued:
		f.Ahead = s.ahead(ctx, t.ID)
	case domain.Running:
		l, _, held, err := task.CurrentLimit(ctx, s.store, t.ID)
		if err != nil {
			slog.WarnContext(ctx, "slack: read the usage limit of a task for its status", "task", t.ID, "err", err)
		}
		f.Limited, f.LimitUntil = err == nil && held, l.Until
	case domain.Starting, domain.Waiting, domain.Delivering, domain.Done, domain.Failed, domain.Unanswered, domain.Superseded, domain.Cancelled:
	}
	return f
}

// ahead is how many queued tasks go before id in the queue, 0 when none does or the queue cannot be read.
func (s *slackStatus) ahead(ctx context.Context, id domain.TaskID) int {
	queue, err := s.store.WaitingQueue(ctx)
	if err != nil {
		slog.WarnContext(ctx, "slack: read the queue for a status", "task", id, "err", err)
		return 0
	}
	for i, q := range queue {
		if q.ID == id {
			return i
		}
	}
	return 0
}

// clock is the time a line reads limits against.
func (s *slackStatus) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}
