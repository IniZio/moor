package machine

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// wakeLine is a task on this machine that waited for the tasks it started, which have all ended, and the line of how
// they did.
type wakeLine struct {
	t    domain.Task
	line string
}

// wakeable is, oldest first and at most free, the tasks on this machine that wait for the tasks they started once those
// all ended. They go ahead of any queued task.
func (h *holding) wakeable(ctx context.Context, free int) []wakeLine {
	if h.c.cfg.StartsEnded == nil {
		return nil
	}
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		h.log.Warn("waiting tasks not woken", "err", err)
		return nil
	}
	var out []wakeLine
	for _, t := range on {
		if len(out) < free && t.WaitsForStarted() {
			out = h.appendEnded(ctx, out, t)
		}
	}
	return out
}

// appendEnded adds t to out with its line once the tasks it started have all ended.
func (h *holding) appendEnded(ctx context.Context, out []wakeLine, t domain.Task) []wakeLine {
	line, ended, err := h.c.cfg.StartsEnded(ctx, t.ID)
	if err != nil {
		h.log.Warn("started tasks not read", "task", t.ID, "err", err)
	}
	if err != nil || !ended {
		return out
	}
	return append(out, wakeLine{t: t, line: line})
}

func wokenIDs(ws []wakeLine) []domain.TaskID {
	out := make([]domain.TaskID, len(ws))
	for i, w := range ws {
		out[i] = w.t.ID
	}
	return out
}

// wake moves a task that waited for the tasks it started back to running, then types the line of how they came out into
// its terminal, so the agent acts on the line only once its tools work again. A move not written leaves it waiting for
// the next tick and types nothing. The line goes under an id, so a runner that typed it drops a repeat. A line the link
// does not take is lost, as an answer to an ask is, and logged.
func (h *holding) wake(ctx context.Context, w wakeLine) {
	out, err := h.c.cfg.Tasks.Report(ctx, w.t.ID, task.Report{Kind: task.StartsEnded, Run: w.t.Run, Runner: h.id})
	if err != nil || len(out.Events) == 0 {
		h.log.Info("not woken", "task", w.t.ID, "err", err)
		return
	}
	send := wire.TermSend{Task: string(w.t.ID), Text: w.line, ID: domain.StartsEndedLineID(w.t.Run, w.line)}
	if err := call(ctx, h.link, wire.KindTermSend, send, &wire.TermSendReply{}); err != nil {
		h.log.Warn("the line of its started tasks not typed", "task", w.t.ID, "err", err)
	}
}

// placeable is the queued tasks a machine with free slots takes now, oldest first: none while it drains.
func (h *holding) placeable(ctx context.Context, m domain.Machine, free int) ([]domain.TaskID, error) {
	if free <= 0 || !m.DrainingSince.IsZero() {
		return nil, nil
	}
	return h.startable(ctx, free)
}

// freeSlots is the one count of free slots, for a task and a Box alike: each starting, running or delivering task holds
// one, a kept done task none, and each running Box other than a task's main one holds one more.
func freeSlots(slots int, m domain.Machine, extra int) int { return slots - m.Running - extra }

// slotsFree is the slots the machine gives tasks now: none while it is revoked or updates. A draining machine gives them
// to the tasks on it that it must finish, and placement gives them no new task.
func (h *holding) slotsFree(m domain.Machine) int {
	if !m.RevokedAt.IsZero() || m.Update.State == domain.UpdateUpdating {
		return 0
	}
	return freeSlots(h.slots, m, h.namedBoxes)
}
