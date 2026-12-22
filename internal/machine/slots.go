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
// the next tick and types nothing.
func (h *holding) wake(ctx context.Context, w wakeLine) {
	out, err := h.c.cfg.Tasks.Report(ctx, w.t.ID, task.Report{Kind: task.StartsEnded, Run: w.t.Run, Runner: h.id})
	if err != nil || len(out.Events) == 0 {
		h.log.Info("not woken", "task", w.t.ID, "err", err)
		return
	}
	h.typeWakeLine(ctx, w)
}

// typeWakeLine types the line of a woken task under its id, so a runner that typed it drops a repeat, and notes it out
// once the runner took it: typed, or held, which the runner keeps and types itself. A line the link did not take has no
// note, so retypeWakeLines sends it again on the next tick.
func (h *holding) typeWakeLine(ctx context.Context, w wakeLine) {
	id := domain.StartsEndedLineID(w.t.Run, w.line)
	send := wire.TermSend{Task: string(w.t.ID), Text: w.line, ID: id}
	if err := call(ctx, h.link, wire.KindTermSend, send, &wire.TermSendReply{}); err != nil {
		h.log.Warn("the line of its started tasks not typed", "task", w.t.ID, "err", err)
		return
	}
	h.report(ctx, w.t.ID, task.Report{Kind: task.Noted, Run: w.t.Run, Text: domain.NoteText(domain.PhaseLineOut, id)})
}

// wakeTail is how many of a running task's newest rows are read for its wake. An agent whose line did not arrive idles,
// so its wake stays among them; one that works soon pushes it out, and is read no more.
const wakeTail = 50

// retypeWakeLines types again the line of each running task on this machine that its wake owes still: its newest state
// row is the wake, and no note after it says the line went out.
func (h *holding) retypeWakeLines(ctx context.Context) {
	if h.c.cfg.StartsEnded == nil {
		return
	}
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		h.log.Warn("woken tasks not read", "err", err)
		return
	}
	for _, t := range on {
		if w, owed := h.owedLine(ctx, t); owed {
			h.typeWakeLine(ctx, w)
		}
	}
}

// owedLine is the line of how t's started tasks ended, when t runs and its wake has not typed it yet.
func (h *holding) owedLine(ctx context.Context, t domain.Task) (wakeLine, bool) {
	if t.State != domain.Running {
		return wakeLine{}, false
	}
	rows, err := h.c.cfg.Store.EventsAfter(ctx, t.ID, max(0, t.LastSeq-wakeTail), wakeTail)
	after, woken := domain.AfterWake(rows)
	if err != nil || !woken {
		return wakeLine{}, false
	}
	line, ended, err := h.c.cfg.StartsEnded(ctx, t.ID)
	if err != nil || !ended || domain.LinesOut(after)[domain.StartsEndedLineID(t.Run, line)] {
		return wakeLine{}, false
	}
	return wakeLine{t: t, line: line}, true
}

// placeable is the queued tasks a machine with free slots takes now, in queue order: none while it drains.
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
