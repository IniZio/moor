package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// startable is up to free waiting tasks, oldest first, that this machine's runner can start. One whose start record
// needs a newer runner is noted and left queued for one, and the tasks after it are offered.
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
	if err != nil {
		return false
	}
	if t.Prepare != nil && t.Prepare.Machine != h.id {
		h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedForMachine, "waits for "+string(t.Prepare.Machine)+", the machine it prepares")})
		return true
	}
	l := t.Lock
	if l == nil && h.c.cfg.Lock != nil {
		l = &domain.Lock{PromptTyped: true}
	}
	n, ok := h.lacks(l)
	if !ok {
		return false
	}
	text := domain.NoteText(domain.PhaseQueuedForRunner, fmt.Sprintf("%s's runner speaks protocol %d; this task %s, which needs %d", h.id, h.proto, n.what, n.proto))
	h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	return true
}

// need is what a start record asks of the runner that starts it, and the first protocol that gives it.
type need struct {
	proto int
	what  string
	of    func(domain.Lock) bool
}

var needs = []need{
	{wire.ProtoPrefetch, "keeps a work tree per repository", func(l domain.Lock) bool { return l.Layout == domain.LayoutPerRepo }},
	{wire.ProtoTypedPrompt, "has its prompt typed once its agent lists the moor tools", func(l domain.Lock) bool { return l.PromptTyped }},
}

// lacks is the newest need of the record l that this machine's runner is too old for. A task with no record needs none.
func (h *holding) lacks(l *domain.Lock) (need, bool) {
	var out need
	for _, n := range needs {
		if l != nil && n.of(*l) && h.proto < n.proto {
			out = n
		}
	}
	return out, out.of != nil
}
