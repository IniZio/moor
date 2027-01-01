package main

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// factsOf reads what a thread's line says of t besides the task: its model host's usage limit, and whether a Box of a
// task that gave up its slot is stopped. A fact that cannot be read is left out of the line, and the line still says
// where the task is.
func (s *slackStatus) factsOf(ctx context.Context, t domain.Task) domain.ThreadFacts {
	f := domain.ThreadFacts{Now: s.clock()}
	if t.HoldsNoSlot() {
		f.Stopped = s.boxStopped(ctx, t)
	}
	if t.State != domain.Running {
		return f
	}
	l, _, held, err := task.CurrentLimit(ctx, s.store, t.ID)
	if err != nil {
		slog.WarnContext(ctx, "slack: read the usage limit of a task for its status", "task", t.ID, "err", err)
	}
	f.Limited, f.LimitUntil = err == nil && held, l.Until
	return f
}

// withNamed has st say the task its agent named that domain.ShownNamed picks: its title in place of the prompt's, and once
// it is done its result and where it is. A task that named none, and one whose names cannot be read, leave st as it is.
func (s *slackStatus) withNamed(ctx context.Context, t domain.Task, st slack.Status) slack.Status {
	if !t.InThread {
		return st
	}
	all, err := s.store.NamedTasks(ctx, t.ID)
	if err != nil {
		slog.WarnContext(ctx, "slack: read the named tasks of a task for its status", "task", t.ID, "err", err)
		return st
	}
	if n, ok := domain.ShownNamed(all); ok {
		st.Title = n.Title
		if n.Done() {
			st.Result, st.ResultLink = n.Result, n.Link()
		}
	}
	return st
}

func (s *slackStatus) boxStopped(ctx context.Context, t domain.Task) bool {
	rows, err := s.store.BoxRows(ctx, t.ID)
	if err != nil {
		slog.WarnContext(ctx, "slack: read the Boxes of a task for its status", "task", t.ID, "err", err)
	}
	return slices.ContainsFunc(domain.BoxStatesOf(rows), func(b domain.NamedBox) bool { return b.State == domain.BoxStopped })
}

// starterOf is how thread k shows the starter of t, such as Kai: the name its first line was written under, read from
// the thread moor keeps. A thread that cannot be read, or that another person opened, names nobody, and the line then
// says no key rather than the wrong one.
func (s *slackStatus) starterOf(ctx context.Context, t domain.Task, k domain.ThreadKey) string {
	th, found, err := s.store.Thread(ctx, k)
	if err != nil {
		slog.WarnContext(ctx, "slack: read the thread of a status", "task", t.ID, "thread", k.Ref, "err", err)
	}
	if err != nil || !found || th.StartedBy != t.StartedBy {
		return ""
	}
	return th.Starter()
}

// clock is the time a line reads limits against.
func (s *slackStatus) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}
