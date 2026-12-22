package machine

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// wake continues, oldest first, the tasks on this machine that wait for the tasks they started, once those all ended,
// while it has free slots, ahead of any queued task. It gives the slots left.
func (h *holding) wake(ctx context.Context, free int) int {
	if h.c.cfg.StartsEnded == nil || free <= 0 {
		return free
	}
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		h.log.Warn("waiting tasks not woken", "err", err)
		return free
	}
	for _, t := range on {
		if free > 0 && t.WaitsForStarted() && h.woke(ctx, t) {
			free--
		}
	}
	return free
}

// woke types the line of how the tasks t started came out into its terminal once they all ended, then moves t back to
// running, and tells whether it did. A line not typed leaves t waiting for the next tick.
func (h *holding) woke(ctx context.Context, t domain.Task) bool {
	line, ended, err := h.c.cfg.StartsEnded(ctx, t.ID)
	if err != nil {
		h.log.Warn("started tasks not read", "task", t.ID, "err", err)
	}
	if err != nil || !ended {
		return false
	}
	if err := call(ctx, h.link, wire.KindTermSend, wire.TermSend{Task: string(t.ID), Text: line}, &wire.TermSendReply{}); err != nil {
		h.log.Warn("the line of its started tasks not typed", "task", t.ID, "err", err)
		return false
	}
	h.report(ctx, t.ID, task.Report{Kind: task.StartsEnded, Run: t.Run})
	return true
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
