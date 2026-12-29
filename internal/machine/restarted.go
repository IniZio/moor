package machine

import (
	"context"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// downBoxes is the Boxes of lt the runner lists neither paused nor running: one a restart of its machine left exited.
func downBoxes(lt wire.ListedTask) []domain.BoxName {
	var out []domain.BoxName
	for _, p := range lt.Parts {
		if n, ok := domain.BoxOfPart(p.Name); ok && p.State != "paused" && p.State != "running" {
			out = append(out, n)
		}
	}
	return out
}

// stopRestarted moves to stopped each Box row of the listed task that says asleep over a Box the runner lists down: a host
// reboot, or a Docker restart with no live-restore, took the memory a sleep kept. Its rows are read once for each run
// this link sees down, as a task whose Box stays down must cost no read per tick; a Box listed paused clears that, so
// the next restart over it is read again. A Box another call holds is left for the next tick.
func (h *holding) stopRestarted(ctx context.Context, t domain.Task, lt wire.ListedTask) {
	if !h.boxOps() {
		return
	}
	if len(pausedBoxes(lt)) > 0 {
		delete(h.downRead, t.ID)
		return
	}
	if down := downBoxes(lt); len(down) > 0 && h.downRead[t.ID] != lt.Run && t.Run == lt.Run {
		h.stopDown(ctx, t, down)
	}
}

func (h *holding) stopDown(ctx context.Context, t domain.Task, down []domain.BoxName) {
	unlock, ok := h.tryBoxLocks(t.ID, down)
	if !ok {
		return
	}
	defer unlock()
	boxes, err := h.boxStates(ctx, t)
	if err != nil {
		h.log.Warn("the Boxes of a task over a restart not read", "task", t.ID, "err", err)
		return
	}
	if h.downRead == nil {
		h.downRead = map[domain.TaskID]int64{}
	}
	h.downRead[t.ID] = t.Run
	stopped := false
	for _, b := range boxes {
		if b.State == domain.BoxAsleep && slices.Contains(down, b.Name) {
			h.boxMoved(ctx, t, b.Name, domain.BoxStopped, "")
			stopped = true
		}
	}
	if stopped {
		h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseBoxStopped, "its machine restarted")})
	}
}
