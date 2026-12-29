package machine

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// command reports what a watch line tells of a Box command that outlived its call, then tells the agent of an end it is
// owed. A line that names no Box, exec or phase moor knows is passed over.
func (h *holding) command(ctx context.Context, l wire.TaskWatchLine) {
	if l.Exec == nil {
		return
	}
	box, err := domain.ParseBoxName(l.Exec.Box)
	phase, known := domain.ParseCommandPhase(l.State)
	if err != nil || !known || l.Exec.N <= 0 {
		h.log.Warn("a command line passed over", "task", l.Task, "box", l.Exec.Box, "state", l.State)
		return
	}
	c := domain.Command{Box: box, N: l.Exec.N, Phase: phase, Code: l.Code}
	out, err := h.c.cfg.Tasks.Report(ctx, domain.TaskID(l.Task), task.Report{Kind: task.CommandHeard, Run: l.Run, Command: c})
	if err != nil {
		h.log.Info("command line not taken", "task", l.Task, "err", err)
		return
	}
	h.tellCommands(ctx, out.Task)
}

// tellCommands types to t's agent the line of each command end it is owed, by the line's id so its runner types it once,
// and records that it went out. A line not typed stays owed, and the next tick sends it again.
func (h *holding) tellCommands(ctx context.Context, t domain.Task) {
	if !t.State.HasSession() || t.HoldsNoSlot() {
		return
	}
	owed := t.OwedCommands()
	if len(owed) == 0 || !h.woken(ctx, t) {
		return
	}
	for _, c := range owed {
		if h.typing(t.ID) {
			return
		}
		send := wire.TermSend{Task: string(t.ID), Text: c.Line(), ID: c.LineID()}
		if err := call(ctx, h.link, wire.KindTermSend, send, &wire.TermSendReply{}); err != nil {
			h.log.Warn("the line of a command's end not typed", "task", t.ID, "err", err)
			return
		}
		h.report(ctx, t.ID, task.Report{Kind: task.CommandTold, Run: t.Run, Command: c})
	}
}

// commandsLost tells each task on the machine whose command runs that the link to its runner dropped, so the command
// holds its slot no more until a watch says it runs.
func (h *holding) commandsLost(ctx context.Context) {
	on, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		h.log.Warn("the tasks of a dropped link not read", "err", err)
		return
	}
	for _, t := range on {
		if t.CommandRuns() {
			h.report(ctx, t.ID, task.Report{Kind: task.CommandsLost, Run: t.Run})
		}
	}
}
