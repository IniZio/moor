package machine

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// runAhead is the run of its saved task that the queued task waits behind, nil when none, and false when the store did
// not say, which holds the task back to the next tick. Only a task that another task started waits so: two runs of one
// saved task on a repository each copy the repository's state at their start, and the later save overwrites the
// earlier. Each tick asks the store again, so the end of the run ahead, however it ends, frees the task on the next one
// and a restart loses nothing.
func (h *holding) runAhead(ctx context.Context, t domain.Task) (*domain.Task, bool) {
	if _, byTask := t.StartedByTask(); !byTask {
		return nil, true
	}
	ahead, found, err := h.c.cfg.Store.RunAhead(ctx, t)
	if err != nil {
		h.log.Warn("start held back to the next tick: run ahead not read", "task", t.ID, "err", err)
		return nil, false
	}
	if !found {
		return nil, true
	}
	return &ahead, true
}
