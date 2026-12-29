package machine

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// heldLines are the lines people typed before the task started that have not gone in, for its start. A failed read
// starts the task without them, and handHeld sends them once it is up.
func (h *holding) heldLines(ctx context.Context, t domain.Task) []wire.HeldLine {
	rows, err := h.c.rowsOf(ctx, t.ID)
	if err != nil {
		h.log.Warn("read the held lines", "task", t.ID, "err", err)
		return nil
	}
	var out []wire.HeldLine
	for _, l := range domain.HeldLines(rows) {
		if l.Waits == domain.HeldStart {
			out = append(out, wire.HeldLine{ID: l.ID, Text: l.Text})
		}
	}
	return out
}

// handed puts the written summary of the conversation in the start of a task that starts again after it ran, and tells
// whether the start goes on. A task whose rows cannot be read is not started: the next tick sends its start again, as a
// start without the summary would say the agent read what it did not.
func (h *holding) handed(ctx context.Context, t domain.Task, s *wire.TaskStart) bool {
	if !t.Reopened() {
		return true
	}
	rows, err := h.c.rowsOf(ctx, t.ID)
	if err != nil {
		h.log.Warn("start held back: the conversation was not read", "task", t.ID, "err", err)
		return false
	}
	s.Handover = domain.Handover(t.Prompt, rows)
	h.offerSession(ctx, t, s)
	return true
}

// handStarted sends a task that is up the lines of its run not typed yet, which its start may not have carried.
func (h *holding) handStarted(ctx context.Context, t domain.Task) {
	rows, err := h.c.rowsOf(ctx, t.ID)
	if err != nil {
		h.log.Warn("read the held lines", "task", t.ID, "err", err)
		return
	}
	h.handHeld(ctx, t, domain.LinesOwed(rows))
}

const heldTail = 200

// handOwed sends a task whose agent is up, or a done one that keeps its session, the lines of its run no note says went
// in, such as a mention a replica that does not hold the link stored and left untyped. A runner before ProtoHeldLines
// could not drop a line sent twice, so it gets none. An idle task that gave up its slot gets its lines once the slot is back.
func (h *holding) handOwed(ctx context.Context, t domain.Task) {
	if !t.State.HasSession() && t.State != domain.Done || t.LinesWaitSlot() || h.proto < wire.ProtoHeldLines || !h.keepsDesk(ctx, t) {
		return
	}
	rows, err := h.c.cfg.Store.EventsAfter(ctx, t.ID, max(0, t.LastSeq-heldTail), heldTail)
	if err != nil {
		h.log.Warn("read the held lines", "task", t.ID, "err", err)
		return
	}
	lines := domain.LinesOwed(rows)
	if len(lines) > 0 && !t.BoxesSleep() && !h.woken(ctx, t) {
		return
	}
	h.handHeld(ctx, t, lines)
}

// keepsDesk tells whether the desk of a done task is still there for a line: a newer run of its work cuts its keep to
// EarlierRunKeep, and the runner removes the desk then, which the SQL read of its keep_until cannot see. Another task
// has its desk while it lives.
func (h *holding) keepsDesk(ctx context.Context, t domain.Task) bool {
	if t.State != domain.Done {
		return true
	}
	newer, err := h.c.cfg.Store.HasNewer(ctx, t)
	if err != nil {
		h.log.Warn("look for a newer run", "task", t.ID, "err", err)
		return false
	}
	return t.Kept(h.c.cfg.Clock.Now(), newer)
}

// handHeld sends the runner the lines given, which drops one it holds or typed. A line typed at once, or sent with no id
// to a runner before ProtoHeldLines, is noted out here, as the runner notes only the lines it held.
func (h *holding) handHeld(ctx context.Context, t domain.Task, lines []domain.HeldLine) {
	for _, l := range lines {
		send := wire.TermSend{Task: string(t.ID), Text: l.Text, ID: l.ID}
		if h.proto < wire.ProtoHeldLines {
			send.ID = ""
		}
		var reply wire.TermSendReply
		if err := call(ctx, h.link, wire.KindTermSend, send, &reply); err != nil {
			h.log.Warn("hand a held line", "task", t.ID, "err", err)
			return
		}
		if send.ID == "" || !reply.Held {
			h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseLineOut, l.ID)})
		}
	}
}
