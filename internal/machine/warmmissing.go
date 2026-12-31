package machine

import (
	"context"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// startCold forgets the warm state the host lacks and starts the Box once more without it, as for a repository with none.
func (h *holding) startCold(ctx context.Context, t domain.Task, name domain.BoxName, prior domain.BoxState, said string, start wire.BoxStart) (BoxOutcome, error) {
	if err := h.c.cfg.Warm.Forget(ctx, h.id, start.Spec.Warm.Key); err != nil {
		h.log.Warn("warm state not forgotten", "task", t.ID, "err", err)
	}
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseWarm, domain.ColdMissing)})
	spec := *start.Spec
	spec.Warm, start.Spec = nil, &spec
	return h.sendBoxStart(ctx, t, name, prior, said, start)
}

// forgetGone forgets the states the runner removed unasked, as a sweep removes the half of one, so no row lists them.
func (h *holding) forgetGone(ctx context.Context, asked []string, gone []wire.WarmGone) {
	for _, g := range gone {
		if slices.Contains(asked, g.Key) {
			continue
		}
		if err := h.c.cfg.Warm.Forget(ctx, h.id, g.Key); err != nil {
			h.log.Warn("warm state not forgotten", "key", g.Key, "err", err)
		}
	}
}
