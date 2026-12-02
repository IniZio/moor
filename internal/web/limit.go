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

// heldWait is what holds a running task back: an agent that needs a person first, then a model usage limit.
func (s *server) heldWait(ctx context.Context, t domain.Task) *waitView {
	if v := s.personWait(ctx, t); v != nil {
		return v
	}
	return s.limitWait(ctx, t)
}

func (s *server) markHeldRows(ctx context.Context, items []domain.TaskListing, rows []rowView) {
	for i, it := range items {
		if v := s.heldWait(ctx, it.Task); v != nil {
			rows[i].Wait, rows[i].Group = waitShort[v.Kind], groupWaiting
		}
	}
}

// personWait is the wait of a running task whose agent shows a dialog or a prompt only a person can answer, with the
// screen's last lines. A task whose events cannot be read shows none.
func (s *server) personWait(ctx context.Context, t domain.Task) *waitView {
	if t.State != domain.Running {
		return nil
	}
	screen, held, err := task.CurrentBlock(ctx, s.deps.Tasks, t.ID)
	if err != nil || !held {
		return nil
	}
	v := waitOf(domain.WaitPerson, "The agent needs you.",
		"It shows a question only a person can answer. Answer it in the terminal; messages for the agent wait until then.")
	v.Screen = screen
	return v
}

// groupWaiting draws a running task that a wait holds back with the waiting ring.
const groupWaiting = domain.StateGroup("waiting")

// markHeld shows a running task that a wait holds back as waiting: its icon, its state and its running part.
func (v *runView) markHeld() {
	v.Row.Group, v.Facts.State = groupWaiting, "Waiting"
	for i, p := range v.Parts {
		if p.Mark == domain.GroupRunning {
			v.Parts[i].Mark, v.Parts[i].Head = groupWaiting, v.Tag
		}
	}
}
