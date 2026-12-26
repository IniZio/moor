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
	return true
}

// handHeld sends the runner of a task that is up the lines people typed while it started, which its start may not
// have carried. The runner drops a line it holds or typed already. A line it typed at once, and any line a runner before
// ProtoHeldLines took with no id, is noted as gone in here, as the runner notes only the lines it held.
func (h *holding) handHeld(ctx context.Context, t domain.Task) {
	for _, l := range h.heldLines(ctx, t) {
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
