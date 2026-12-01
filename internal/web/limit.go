package web

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// limitWait is the wait of a running task whose model host refused for a usage limit its desk proxy saw last. A task
// whose events cannot be read shows none.
func (s *server) limitWait(ctx context.Context, t domain.Task) *waitView {
	if t.State != domain.Running {
		return nil
	}
	l, at, held, err := task.CurrentLimit(ctx, s.deps.Tasks, t.ID)
	if err != nil || !held {
		return nil
	}
	return limitView(l, at, s.now())
}

// limitView names the host and, only when its answer gave one, when the limit resets.
func limitView(l task.Limit, at, now time.Time) *waitView {
	more := l.Host + " reached its usage limit."
	switch {
	case l.Until.IsZero():
	case l.Until.After(now):
		more = l.Host + " reached its usage limit at " + utcClock(at, now) + ". It resets at " + utcClock(l.Until, now) + "."
	default:
		more = l.Host + " reached its usage limit at " + utcClock(at, now) + ". It was to reset at " + utcClock(l.Until, now) +
			"; the wait ends at the agent's next answer from it."
	}
	return waitOf(domain.WaitModelLimit, "Waiting for the model usage limit to reset.", more)
}

func utcClock(t, now time.Time) string {
	if t.UTC().Format(time.DateOnly) != now.UTC().Format(time.DateOnly) {
		return when(t) + " UTC"
	}
	return hhmm(t) + " UTC"
}

func (s *server) markLimits(ctx context.Context, items []domain.TaskListing, rows []rowView) {
	for i, it := range items {
		if s.limitWait(ctx, it.Task) != nil {
			rows[i].Wait = waitShort[domain.WaitModelLimit]
		}
	}
}
