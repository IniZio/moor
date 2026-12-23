package machine

import (
	"cmp"
	"context"
	"errors"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// memoryFloor is the least available memory a host takes a new task with. engine-03 had 2 GiB available when two
// agent sessions dropped, and a PR-evidence task's app stack and browser take about this much.
const memoryFloor = 4 << 30

// DefaultCPUFloor is the fewest free processors a host takes a new task with, unless the operator sets another. On
// 2026-12-20 at load 64 the task containers of a 12-processor host got about 1.15, and the page waits of regression
// cases timed out. A check's dev server and browser need about two.
const DefaultCPUFloor = 2

// shortOf asks the runner's host what it is short of, the zero value when it is short of nothing. A runner before
// runner.report is asked no more on this link, and one whose report fails takes the task, as a machine did before the
// floors. Free processors not known are no shortage.
func (h *holding) shortOf(ctx context.Context, m domain.Machine) domain.HostShort {
	who := cmp.Or(m.Name, string(h.id))
	if h.noReport.Load() {
		return domain.HostShort{}
	}
	var rep wire.RunnerReportReply
	err := tickCall(ctx, h.link, wire.KindRunnerReport, wire.RunnerReport{}, &rep)
	switch {
	case errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}):
		h.noReport.Store(true)
	case err != nil:
		h.log.Warn("host not read, placing as before", "err", err)
	case rep.MemAvailable < memoryFloor:
		return domain.HostShort{Phase: domain.PhaseLowMemory, Detail: who + " has under " + strconv.Itoa(memoryFloor>>30) + " GiB available"}
	case rep.CPUFree != nil && *rep.CPUFree < float64(*h.c.cfg.CPUFloor):
		return domain.HostShort{Phase: domain.PhaseLowCPU, Detail: who + " has under " + strconv.Itoa(*h.c.cfg.CPUFloor) + " processors free"}
	}
	return domain.HostShort{}
}

// heldBack tells whether the host is short of something while this machine would take ids, and if so notes it on each
// of them. The note reads the same on every tick, so a task gets it once. The machine row says the shortage while it
// holds tasks back, and nothing once the machine would take none or its host is short of nothing, so a wait read from
// the row never names a shortage that ended.
func (h *holding) heldBack(ctx context.Context, m domain.Machine, ids []domain.TaskID) bool {
	var short domain.HostShort
	if len(ids) > 0 {
		short = h.shortOf(ctx, m)
	}
	if short != m.Short {
		if err := h.c.cfg.Store.NoteShort(ctx, h.id, short); err != nil {
			h.log.Warn("shortage not kept on the machine", "err", err)
		}
	}
	if short == (domain.HostShort{}) {
		return false
	}
	text := domain.NoteText(short.Phase, short.Detail)
	for _, id := range ids {
		t, err := h.c.cfg.Store.Load(ctx, id)
		if err != nil {
			h.log.Warn("shortage not noted", "task", id, "err", err)
			continue
		}
		h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	}
	return true
}
