package machine

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// waitsBehind tells whether the queued task is held for the run of its saved task that is ahead of it, and notes which
// run on it. Only a task that another task started waits so: two runs of one saved task on a repository each copy the
// repository's state at their start, and the later save overwrites the earlier. Each tick asks the store again, so the
// end of the run ahead, however it ends, frees the task on the next one and a restart loses nothing.
func (h *holding) waitsBehind(ctx context.Context, t domain.Task) bool {
	if _, byTask := t.StartedByTask(); !byTask {
		return false
	}
	ahead, found, err := h.c.cfg.Store.RunAhead(ctx, t)
	if err != nil {
		h.log.Warn("start held back to the next tick: run ahead not read", "task", t.ID, "err", err)
		return true
	}
	if !found {
		return false
	}
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedBehind, string(ahead.Spec.Name)+" #"+string(ahead.ID))})
	return true
}
