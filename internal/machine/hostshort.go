package machine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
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

// DefaultSwapFloor is the least swap a host keeps free while Boxes sleep on it, unless the operator sets another: other
// users of engine-03's swap moved by 2.3 GiB in the one spike that measured a sleeping Box.
const DefaultSwapFloor = 6 << 30

// hostReport asks the runner's host for its report. A runner before runner.report, and one whose tasks run on other
// hosts, is asked no more on this link.
func (h *holding) hostReport(ctx context.Context) (wire.RunnerReportReply, bool) {
	if h.noReport.Load() {
		return wire.RunnerReportReply{}, false
	}
	var rep wire.RunnerReportReply
	err := tickCall(ctx, h.link, wire.KindRunnerReport, wire.RunnerReport{}, &rep)
	switch {
	case errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}):
		h.noReport.Store(true)
	case err != nil:
		h.log.Warn("host not read, placing as before", "err", err)
	case rep.NotHost:
		h.noReport.Store(true)
	default:
		return rep, true
	}
	return rep, false
}

// shortOf asks the runner's host what it is short of, the zero value when it is short of nothing. Free processors not
// known are no shortage.
func (h *holding) shortOf(ctx context.Context, m domain.Machine) domain.HostShort {
	who := cmp.Or(m.Name, string(h.id))
	rep, ok := h.hostReport(ctx)
	switch {
	case !ok:
	case rep.MemAvailable < memoryFloor:
		return domain.HostShort{Phase: domain.PhaseLowMemory, Detail: who + " has under " + strconv.Itoa(memoryFloor>>30) + " GiB available"}
	case rep.CPUFree != nil && *rep.CPUFree < float64(*h.c.cfg.CPUFloor):
		return domain.HostShort{Phase: domain.PhaseLowCPU, Detail: who + " has under " + strconv.Itoa(*h.c.cfg.CPUFloor) + " processors free"}
	}
	return domain.HostShort{}
}

// shortage is what the host is short of while the pass would wake or start a task, which only then asks the runner,
// and the zero value otherwise. The machine row says the shortage while it holds tasks back, and nothing once the
// machine would take none or its host is short of nothing, so a wait read from the row never names a shortage that ended.
func (h *holding) shortage(ctx context.Context, m domain.Machine, would bool) domain.HostShort {
	var short domain.HostShort
	if would {
		short = h.shortOf(ctx, m)
	}
	if short != m.Short {
		if err := h.c.cfg.Store.NoteShort(ctx, h.id, short); err != nil {
			h.log.Warn("shortage not kept on the host", "err", err)
		}
	}
	return short
}

// noteShort notes the shortage on each task it holds back: those that would wake and those that would start. The note
// reads the same on every tick, so a task gets it once.
func (h *holding) noteShort(ctx context.Context, short domain.HostShort, wakes []wakeLine, q *queueRead, starts []domain.TaskID) {
	text := domain.NoteText(short.Phase, short.Detail)
	for _, w := range wakes {
		h.report(ctx, w.t.ID, task.Report{Kind: task.Noted, Run: w.t.Run, Text: text})
	}
	for _, id := range starts {
		t, ok := q.tasks[id]
		if !ok {
			h.log.Warn("shortage not noted: task not read", "task", id)
			continue
		}
		h.report(ctx, id, task.Report{Kind: task.Noted, Run: t.Run, Text: text})
	}
}

// sleepersOf is the listed tasks with the time each fell asleep, which is the newest asleep note of the task.
func (h *holding) sleepersOf(ctx context.Context, asleep []wire.ListedTask) ([]domain.Sleeper, error) {
	out := make([]domain.Sleeper, len(asleep))
	for i, lt := range asleep {
		out[i].Task = domain.TaskID(lt.Task)
		row, found, err := h.c.cfg.Store.NewestNote(ctx, out[i].Task, domain.PhaseBoxAsleep)
		if err != nil {
			return nil, fmt.Errorf("look for the asleep note of %s: %w", lt.Task, err)
		}
		if found {
			out[i].Since = row.At
		}
	}
	return out, nil
}

// stopLongestAsleep stops the Boxes of the task that has slept longest while the host is under a floor, one task a tick,
// and reads the host only while a listed Box is asleep.
func (h *holding) stopLongestAsleep(ctx context.Context, listed []wire.ListedTask) error {
	asleep := slices.DeleteFunc(slices.Clone(listed), func(lt wire.ListedTask) bool { return len(pausedBoxes(lt)) == 0 })
	if len(asleep) == 0 || !h.boxOps() {
		return nil
	}
	rep, ok := h.hostReport(ctx)
	floors := domain.HostFloors{Swap: *h.c.cfg.SwapFloor, Memory: memoryFloor}
	free := domain.HostFree{Swap: rep.SwapFree, Memory: rep.MemAvailable}
	if !ok || !floors.Under(free) {
		return nil
	}
	asleep = slices.DeleteFunc(asleep, func(lt wire.ListedTask) bool { return !h.givesUpSlot(ctx, lt) })
	sleepers, err := h.sleepersOf(ctx, asleep)
	if err != nil {
		return err
	}
	id, evict := domain.EvictLongestAsleep(free, floors, sleepers)
	if !evict {
		return nil
	}
	lt := asleep[slices.IndexFunc(asleep, func(lt wire.ListedTask) bool { return lt.Task == string(id) })]
	h.log.Info("stopping the Boxes that have slept longest: the host is short of swap or memory", "task", id)
	return h.stopBoxes(ctx, lt, pausedBoxes(lt))
}

// givesUpSlot tells a listed task whose Boxes still sleep: one that has its slot back is woken, not stopped.
func (h *holding) givesUpSlot(ctx context.Context, lt wire.ListedTask) bool {
	t, err := h.c.cfg.Store.Load(ctx, domain.TaskID(lt.Task))
	return err == nil && t.BoxesSleep() && t.Run == lt.Run
}
