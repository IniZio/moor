package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Edit makes the thread's status say how the task ended. A post of it in flight is waited for and then edited; a thread
// with no claim yet is left to its status, which reads the task once it claims.
func (s *slackStatus) Edit(ctx context.Context, t domain.Task, th endedThread) {
	if th.status == "" {
		return
	}
	at, err := slack.PlaceOf(th.key.Ref)
	if err == nil {
		err = s.ended(ctx, t, th.key, at)
	}
	if err != nil {
		slog.WarnContext(ctx, "slack: edit a status at the task's move", "task", t.ID, "thread", th.key.Ref, "err", err)
		if !t.State.Live() {
			s.told(ctx, t.ID, err, "The Slack status does not say how the task ended, as ")
		}
	}
}

// ended edits the thread's message into where t is now, its end or where it waits, once no post is in flight on it, and
// says why it cannot when the message was lost.
func (s *slackStatus) ended(ctx context.Context, t domain.Task, k domain.ThreadKey, at slack.Place) error {
	claim, found, err := s.settled(ctx, k)
	switch {
	case err != nil || !found:
		return err
	case claim.State != domain.ClaimPosted:
		return errLostStatus
	}
	return s.retried(ctx, func(ctx context.Context) error { return s.editStatus(ctx, at, claim.At, t, "") })
}

// watchTasks has ends edit the thread's status of each task of tasks as it moves, and as it gives up its slot, gets it
// back or meets its model host's usage limit, so the line says where the task is, and how it ended once it did.
func watchTasks(tasks *task.Service, ends *endEdits) {
	tasks.NotifyMoved(ends.moved)
	tasks.NotifyMoved(ends.lines)
	tasks.NotifyHeld(ends.held)
}

// endedThread is the thread a task that ended was started on, and the timestamp of its status message.
type endedThread struct {
	key    domain.ThreadKey
	status string
}

// endEditor edits, for a surface, the message its thread kept of a task's start.
type endEditor interface {
	Edit(ctx context.Context, t domain.Task, th endedThread)
}

type taskThreads interface {
	ThreadOfTask(ctx context.Context, id domain.TaskID) (domain.ThreadKey, string, bool, error)
}

// endEdits is the one watcher of tasks that end. It finds the thread a task was started on and hands the task to the
// editor of that thread's surface, so a surface plugs in as an editor beside the others and not as a watcher.
type endEdits struct {
	offRead
	find    func(ctx context.Context, t domain.Task) (endedThread, bool, error)
	editors map[string]endEditor
}

func newEndEdits(threads taskThreads, editors map[string]endEditor) *endEdits {
	find := func(ctx context.Context, t domain.Task) (endedThread, bool, error) {
		k, ref, found, err := threads.ThreadOfTask(ctx, t.ID)
		return endedThread{key: k, status: ref}, found, err //nolint:wrapcheck // the store names the task
	}
	return &endEdits{find: find, editors: editors}
}

// moved is the task service's callback: a task that moved into an end is edited off its caller, so a slow surface never
// holds a task's move. The edit needs the bot token alone, so it does not wait for the Slack link. A task that moved
// within its end, or not into one, is left.
func (e *endEdits) moved(ctx context.Context, t domain.Task, from domain.State) {
	if from == t.State || t.State.Live() {
		return
	}
	e.edit(ctx, t)
}

// lines is the task service's callback for a task that moved between states that are not ends: the thread's status says
// where it is now, so a task that left the queue, went idle or got its slot back does not leave a line that says what it was.
func (e *endEdits) lines(ctx context.Context, t domain.Task, from domain.State) {
	if from == t.State || !t.State.Live() {
		return
	}
	e.edit(ctx, t)
}

// held is the task service's callback for a task that gave up its slot, got it back, or met its model host's usage limit
// without a move between states.
func (e *endEdits) held(ctx context.Context, t domain.Task) {
	if t.State.Live() {
		e.edit(ctx, t)
	}
}

// edit hands the task to the editor of its thread's surface, off its caller.
func (e *endEdits) edit(ctx context.Context, t domain.Task) {
	edit := func(ctx context.Context) {
		th, found, err := e.find(ctx, t)
		if err != nil {
			slog.WarnContext(ctx, "find the thread of an ended task", "task", t.ID, "err", err)
			return
		}
		if ed := e.editors[th.key.Surface]; found && ed != nil {
			ed.Edit(ctx, t, th)
		}
	}
	e.run(ctx, edit)
}

// offRead runs work off its caller, within a minute: through runner, the portal's, which a shutdown waits for, or on a
// wait group of its own when runner is nil.
type offRead struct {
	runner func(ctx context.Context, fn func(context.Context))
	runs   sync.WaitGroup
}

func (o *offRead) run(ctx context.Context, fn func(context.Context)) {
	if o.runner != nil {
		o.runner(ctx, fn)
		return
	}
	o.runs.Go(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		fn(ctx)
	})
}

// wait waits for the work begun on its own wait group.
func (o *offRead) wait() { o.runs.Wait() }
