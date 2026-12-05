package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// startable is up to free waiting tasks, oldest first, that this machine's runner can start. One whose start record keeps
// trees the runner cannot lay out is noted and left queued for a newer runner, and the tasks after it are offered.
func (h *holding) startable(ctx context.Context, free int) ([]domain.TaskID, error) {
	passed := map[domain.TaskID]bool{}
	for {
		limit := free + len(passed)
		ids, err := h.c.cfg.Store.WaitingTasks(ctx, limit)
		if err != nil {
			return nil, fmt.Errorf("waiting tasks: %w", err)
		}
		out, more := h.sift(ctx, ids, passed)
		if !more || len(ids) < limit {
			return out[:min(len(out), free)], nil
		}
	}
}

// sift gives the ids this machine can start, adding to passed each it newly leaves, and whether it left any.
func (h *holding) sift(ctx context.Context, ids []domain.TaskID, passed map[domain.TaskID]bool) (out []domain.TaskID, more bool) {
	for _, id := range ids {
		switch {
		case passed[id]:
		case h.passes(ctx, id):
			passed[id], more = true, true
		default:
			out = append(out, id)
		}
	}
	return out, more
}

// passes tells whether this machine leaves the task for another, noting why on it. A task that cannot be read is offered.
func (h *holding) passes(ctx context.Context, id domain.TaskID) bool {
	t, err := h.c.cfg.Store.Load(ctx, id)
	if err != nil || !h.cannotLayOut(t.Layout()) {
		return false
	}
	text := domain.NoteText(domain.PhaseQueuedForRunner, fmt.Sprintf("%s's runner speaks protocol %d; this task keeps a work tree per repository, which needs %d", h.id, h.proto, wire.ProtoPrefetch))
	h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	return true
}

// cannotLayOut is true for a layout this machine's runner cannot lay the work trees out in.
func (h *holding) cannotLayOut(l domain.Layout) bool {
	return l == domain.LayoutPerRepo && h.proto < wire.ProtoPrefetch
}
