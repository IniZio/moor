package conversation

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// RunnerReconnecting is why a line to a running task fails while its runner's link is not there.
const RunnerReconnecting = "The runner is reconnecting to the portal."

// AgentUnreached is why a line was not typed when its fault has no words for a person, such as a closed connection.
const AgentUnreached = "moor could not reach the agent's session."

// NoLongerTyped is why a line to a task that took its last line, such as a cancelled one, fails.
const NoLongerTyped = "This task can no longer be typed to. Re-run to continue."

// SeatHeld refuses a line while another person, whose name it is, holds the steering seat, which may be mid-line: a
// pasted line would join theirs.
type SeatHeld string

func (h SeatHeld) Error() string { return string(h) + " has the keyboard." }

func (h SeatHeld) queued() string {
	return "Reply saved. It is typed when " + string(h) + " lets go of the keyboard."
}

// Refusal is why a line was not typed, as a person reads it.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// Why words why a call to the session of task id failed with err, empty for an unknown task and for a fault. A refusal
// on a task with no session yet, such as a steer sent while it starts, is told as no live session, not as a task that
// can no longer be typed to.
func Why(ctx context.Context, tasks Tasks, id domain.TaskID, err error) string {
	if errors.Is(err, domain.ErrNotFound) {
		return ""
	}
	state, t, ok := noSession(ctx, tasks, id, err)
	refused := errors.Is(err, domain.ErrRefused)
	switch {
	case ok && t.State.HasSession() && !refused:
		return RunnerReconnecting
	case ok && (!refused || noSessionYet(t)):
		if t.ID != "" && t.Rerunnable() {
			state += " Re-run to continue."
		}
		return strings.TrimSpace("The task has no live session. " + state)
	case refused:
		return NoLongerTyped
	}
	return ""
}

// plain is why err, a failed call to the session of task id, reads to a person: a refusal's own words, else Why's, else
// AgentUnreached. A fault with no such words, such as a closed connection, goes to the log alone as what, so no
// internal address reaches a page.
func plain(ctx context.Context, tasks Tasks, id domain.TaskID, what string, err error) string {
	if r, ok := errors.AsType[Refusal](err); ok {
		return string(r)
	}
	if why := Why(ctx, tasks, id, err); why != "" {
		return why
	}
	slog.WarnContext(ctx, what, "task", id, "err", err)
	return AgentUnreached
}

// noSession tells whether err means the task has no session to reach, and words the task's state and failure for
// the answer, with the task when it loaded. A session that cannot be read on a task that is not running, such as one
// that failed before its session started, is no session; on a running task it is a fault.
func noSession(ctx context.Context, tasks Tasks, id domain.TaskID, err error) (string, domain.Task, bool) {
	t, loadErr := tasks.Load(ctx, id)
	switch {
	case loadErr != nil && errors.Is(err, domain.ErrNoSession):
		return "", domain.Task{}, true
	case loadErr != nil || (t.State.HasSession() && !errors.Is(err, domain.ErrNoSession)):
		return "", domain.Task{}, false
	}
	state := "It is " + t.State.String()
	if t.Failure != "" {
		state += ": " + t.Failure
	}
	return state + ".", t, true
}

// noSessionYet is true when a task is live but its agent is not in a session: queued, starting, or past its turns.
func noSessionYet(t domain.Task) bool { return t.State.Live() && !t.State.HasSession() }
