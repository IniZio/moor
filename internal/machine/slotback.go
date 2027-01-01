package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// giveSlotBack gives a task that gave up its slot one again, wakes its Boxes, then types the answers it is owed, or that
// it has its slot when it is owed none. A person's line held for the task is the wake once its Boxes run, so the slot-back
// line is noted out and not typed ahead of it. A line not typed stays owed, and typeOwed sends it on the next tick.
func (h *holding) giveSlotBack(ctx context.Context, t domain.Task) {
	out, err := h.c.cfg.Tasks.Report(ctx, t.ID, task.Report{Kind: task.SlotBack, Run: t.Run, Runner: h.id})
	if err != nil || len(out.Events) == 0 {
		h.log.Info("slot not given back", "task", t.ID, "err", err)
		return
	}
	if id, owed := domain.SlotBackOwed(t.Run, out.Events); owed {
		h.typeSlotBack(ctx, t, id)
	}
}

func (h *holding) typeSlotBack(ctx context.Context, t domain.Task, id string) {
	if !h.woken(ctx, t) || h.typing(t.ID) {
		return
	}
	boxes, err := h.boxStates(ctx, t)
	if err != nil {
		h.log.Warn("the Boxes of a slot given back not read", "task", t.ID, "err", err)
		return
	}
	n := 0
	if h.c.cfg.AnswersDue != nil {
		n, err = h.c.cfg.AnswersDue(ctx, t.ID, func(ask int64, text string) error {
			return call(ctx, h.link, wire.KindTermSend, wire.TermSend{Task: string(t.ID), Text: text, ID: fmt.Sprintf("answer-%d-%d", t.Run, ask)}, &wire.TermSendReply{})
		})
	}
	if err == nil && n == 0 {
		var held bool
		if held, err = h.heldLineWakes(ctx, t, boxes); err == nil && !held {
			err = call(ctx, h.link, wire.KindTermSend, wire.TermSend{Task: string(t.ID), Text: domain.SlotBackWords(boxes), ID: id}, &wire.TermSendReply{})
		}
	}
	if err != nil {
		h.log.Warn("the line of a slot given back not typed", "task", t.ID, "err", err)
		return
	}
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseLineOut, id)})
}

// heldLineWakes tells whether a person's line held for t is typed next, and wakes the agent itself, so the slot-back line
// before it would only be a turn of its own. A line that tells the agent to box_start a stopped Box is typed either way.
func (h *holding) heldLineWakes(ctx context.Context, t domain.Task, boxes []domain.NamedBox) (bool, error) {
	if domain.SlotBackWords(boxes) != domain.SlotBackLine {
		return false, nil
	}
	rows, err := h.c.cfg.Store.EventsAfter(ctx, t.ID, max(0, t.LastSeq-heldTail), heldTail)
	if err != nil {
		return false, fmt.Errorf("read the held lines: %w", err)
	}
	return len(domain.LinesOwed(rows)) > 0, nil
}

// typing tells whether a line to task id stays owed for the next tick, as a person is in the middle of theirs.
func (h *holding) typing(id domain.TaskID) bool { return h.c.cfg.Typing != nil && h.c.cfg.Typing(id) }

// typeOwed types the line t's slot given back owes still.
func (h *holding) typeOwed(ctx context.Context, t domain.Task) {
	if !t.State.HasSession() || t.HoldsNoSlot() {
		return
	}
	rows, err := h.c.cfg.Store.EventsAfter(ctx, t.ID, max(0, t.LastSeq-wakeTail), wakeTail)
	if err != nil {
		h.log.Warn("the rows of a slot given back not read", "task", t.ID, "err", err)
		return
	}
	if id, owed := domain.SlotBackOwed(t.Run, rows); owed {
		h.typeSlotBack(ctx, t, id)
	}
}

// slotGivenUp asks for the slot of a task that gave it up, and refuses the call that needs it until it has it.
func (c *Control) slotGivenUp(ctx context.Context, t domain.Task) error {
	if !t.GaveUpSlot() {
		return nil
	}
	if _, err := c.cfg.Tasks.WantSlot(ctx, t.ID); err != nil {
		return err //nolint:wrapcheck // the task service names the task
	}
	return domain.ErrSlotGivenUp
}
