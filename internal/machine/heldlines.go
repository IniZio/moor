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

// handHeld sends the runner of a task that is up the lines people typed while it started, which its start may not
// have carried. The runner drops a line it holds or typed already. A runner before ProtoHeldLines takes no id, so the
// line is noted as gone in once it took it.
func (h *holding) handHeld(ctx context.Context, t domain.Task) {
	for _, l := range h.heldLines(ctx, t) {
		send := wire.TermSend{Task: string(t.ID), Text: l.Text, ID: l.ID}
		if h.proto < wire.ProtoHeldLines {
			send.ID = ""
		}
		if err := call(ctx, h.link, wire.KindTermSend, send, &wire.TermSendReply{}); err != nil {
			h.log.Warn("hand a held line", "task", t.ID, "err", err)
			return
		}
		if send.ID == "" {
			h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseLineOut, l.ID)})
		}
	}
}
