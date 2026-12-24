package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// startable is the waiting tasks, in queue order, that this machine's runner can start and whose slots the free ones
// cover. One whose start record needs a newer runner, or that holds more slots than the machine has, is noted and left
// queued, and the tasks after it are offered.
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
			return h.fitting(ctx, out, free), nil
		}
	}
}

// fitting is the head of ids whose slots the free ones cover, cut as domain.CutQueue cuts a queue. A task that cannot be
// read holds one.
func (h *holding) fitting(ctx context.Context, ids []domain.TaskID, free int) []domain.TaskID {
	q := make([]domain.QueuedTask, len(ids))
	for i, id := range ids {
		q[i] = domain.QueuedTask{ID: id, Slots: 1}
		if t, err := h.c.cfg.Store.Load(ctx, id); err == nil {
			q[i].Slots = t.Slots()
		}
	}
	fit, _, _ := domain.CutQueue(q, free)
	return ids[:len(fit)]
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
	if h.waitsBehind(ctx, t) {
		return true
	}
	if t.Slots() > h.slots {
		h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedForMachine, fmt.Sprintf("waits for a machine with %d slots; %s has %d", t.Slots(), h.id, h.slots))})
		return true
	}
	if t.Prepare != nil && t.Prepare.Machine != h.id {
		h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedForMachine, "waits for "+string(t.Prepare.Machine)+", the machine it prepares")})
		return true
	}
	if t.Lock == nil && h.c.cfg.Lock != nil {
		t.Lock = &domain.Lock{PromptTyped: true}
	}
	n, ok := h.lacks(t)
	if !ok {
		return false
	}
	text := domain.NoteText(domain.PhaseQueuedForRunner, fmt.Sprintf("%s's runner speaks protocol %d; this task %s, which needs %d", h.id, h.proto, n.what, n.proto))
	h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	return true
}

// need is what a task and its start record ask of the runner that starts it, and the first protocol that gives it.
type need struct {
	proto int
	what  string
	of    func(domain.Task) bool
}

var needs = []need{
	{wire.ProtoPrefetch, "keeps a work tree per repository", func(t domain.Task) bool { return t.Layout() == domain.LayoutPerRepo }},
	{wire.ProtoTypedPrompt, "has its prompt typed once its agent lists the moor tools", func(t domain.Task) bool { return t.Lock != nil && t.Lock.PromptTyped }},
	{wire.ProtoWarmSave, "saves its Box as its repository's warm state", func(t domain.Task) bool { return t.Prepare != nil }},
}

// lacks is the newest need of t that this machine's runner is too old for.
func (h *holding) lacks(t domain.Task) (need, bool) {
	var out need
	for _, n := range needs {
		if n.of(t) && h.proto < n.proto {
			out = n
		}
	}
	return out, out.of != nil
}
