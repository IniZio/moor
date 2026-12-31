package machine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// sleepBox puts the running Boxes of a task that is done or holds no slot to sleep, beside the tick under their locks:
// pushing a Box's memory out takes longer than a tick waits on a reply. A runner before box.sleep has them stopped.
func (h *holding) sleepBox(ctx context.Context, lt wire.ListedTask) error {
	if h.proto < wire.ProtoBoxSleep {
		return h.stopBox(ctx, lt)
	}
	names := runningBoxes(lt)
	if !h.boxOps() || len(names) == 0 {
		return nil
	}
	unlock, ok := h.tryBoxLocks(domain.TaskID(lt.Task), names)
	if !ok {
		return nil
	}
	h.wg.Go(func() {
		defer unlock()
		if err := h.sleepLocked(ctx, lt, names); err != nil {
			h.log.Warn("Boxes not put to sleep", "task", lt.Task, "err", err)
		}
	})
	return nil
}

// sleepLocked records nothing for a link cut short: the next tick lists the Boxes as they are, and a sleep finds them asleep.
func (h *holding) sleepLocked(ctx context.Context, lt wire.ListedTask, names []domain.BoxName) error {
	t, err := h.c.cfg.Store.Load(ctx, domain.TaskID(lt.Task))
	if err != nil || !t.BoxesSleep() || t.Run != lt.Run {
		return nil //nolint:nilerr // the next tick reads it again
	}
	var slept wire.BoxSleepReply
	err = call(ctx, h.link, wire.KindBoxSleep, wire.BoxSleep{Fence: fenceOf(t)}, &slept)
	var we *wire.Error
	switch {
	case errors.As(err, &we) && we.Code != wire.CodeCancelled && we.Code != wire.CodeBusy:
		return h.sleepFailed(ctx, t, names, we.Msg)
	case err != nil:
		return fmt.Errorf("sleep the Boxes of %s: %w", t.ID, err)
	}
	var memory, swap uint64
	for _, b := range slept.Boxes {
		name, err := domain.ParseBoxName(b.Name)
		if err != nil {
			return fmt.Errorf("sleep the Boxes of %s: the runner names %w", t.ID, err)
		}
		h.boxMoved(ctx, t, name, domain.BoxAsleep, heldWords(b.Memory, b.Swap))
		memory, swap = memory+b.Memory, swap+b.Swap
	}
	if len(slept.Boxes) > 0 {
		h.asleepNote(ctx, t, heldWords(memory, swap))
	}
	h.log.Info("put the Boxes of a task that holds no slot to sleep", "task", t.ID, "run", t.Run, "boxes", len(slept.Boxes))
	return nil
}

// sleepFailed tells a failed sleep once, by where it left each Box: one paused stays asleep, and one running stops.
func (h *holding) sleepFailed(ctx context.Context, t domain.Task, names []domain.BoxName, line string) error {
	var listed wire.TaskListReply
	if err := tickCall(ctx, h.link, wire.KindTaskList, wire.TaskList{}, &listed); err != nil {
		return fmt.Errorf("sleep the Boxes of %s: %s, then list them: %w", t.ID, line, err)
	}
	i := slices.IndexFunc(listed.Tasks, func(lt wire.ListedTask) bool { return lt.Task == string(t.ID) })
	if i < 0 {
		return nil
	}
	paused := pausedBoxes(listed.Tasks[i])
	for _, n := range names {
		if slices.Contains(paused, n) {
			h.boxMoved(ctx, t, n, domain.BoxAsleep, line)
		}
	}
	if slices.ContainsFunc(names, func(n domain.BoxName) bool { return slices.Contains(paused, n) }) {
		h.asleepNote(ctx, t, line)
	}
	running := slices.DeleteFunc(slices.Clone(names), func(n domain.BoxName) bool { return !slices.Contains(runningBoxes(listed.Tasks[i]), n) })
	for _, n := range running {
		if err := call(ctx, h.link, wire.KindBoxStop, wire.BoxStop{Fence: fenceOf(t), Name: string(n)}, nil); err != nil {
			return fmt.Errorf("stop Box %s of %s, which could not sleep: %w", n, t.ID, err)
		}
		h.boxMoved(ctx, t, n, domain.BoxStopped, "")
	}
	if len(running) > 0 {
		h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseBoxStopped, "it could not sleep: "+line)})
	}
	return nil
}

// asleepNote's time keeps two sleeps of one run apart, as a note a run already has is not written again.
func (h *holding) asleepNote(ctx context.Context, t domain.Task, held string) {
	at := h.c.cfg.Clock.Now().UTC().Format(time.RFC3339Nano)
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseBoxAsleep, held+", since "+at)})
}

func heldWords(memory, swap uint64) string {
	return domain.Size(int64(memory)) + " in memory, " + domain.Size(int64(swap)) + " in swap" //nolint:gosec // a Box holds far under 8 EiB
}

// wakeBoxes wakes the Boxes names of t that its rows do not say are ready, or that the runner's last listing shows paused,
// as a sleep whose reply was lost leaves a ready row over a paused Box. It is false when a Box is busy with another
// call, the link cut a wake short or the task moved on, so what follows the wake waits for a later tick.
func (h *holding) wakeBoxes(ctx context.Context, t domain.Task, names []domain.BoxName) bool {
	if len(names) == 0 || !h.boxOps() {
		return true
	}
	unlock, ok := h.tryBoxLocks(t.ID, names)
	if !ok {
		return false
	}
	defer unlock()
	t, err := h.c.cfg.Store.Load(ctx, t.ID)
	if err != nil || t.BoxesSleep() || !t.State.Live() {
		return false
	}
	for _, n := range names {
		if err := h.wakeBox(ctx, t, n); err != nil {
			h.log.Warn("Box not woken", "task", t.ID, "box", n, "err", err)
			return false
		}
	}
	return true
}

// woken is wakeBoxes for every Box of t that is ready or asleep, the one wake that a line owed to t's agent waits for.
// A Box read wrongly or cut short leaves the line owed for a later tick. A done task's Boxes sleep on until a message.
func (h *holding) woken(ctx context.Context, t domain.Task) bool {
	if t.State == domain.Done {
		return true
	}
	boxes, err := h.boxStates(ctx, t)
	if err != nil {
		h.log.Warn("the Boxes of a task owed a line not read", "task", t.ID, "err", err)
		return false
	}
	return h.wakeBoxes(ctx, t, awakeOrAsleep(boxes))
}

func (h *holding) wakeBox(ctx context.Context, t domain.Task, n domain.BoxName) error {
	l, err := h.c.boxLaunchOf(ctx, t)
	var refused *wire.Error
	switch {
	case errors.As(err, &refused):
		return nil
	case err != nil:
		return err
	case l.lent != nil:
		_, err = h.startLent(ctx, t, *l.lent, n, false)
		return err
	}
	start, boxes, err := h.boxStartBase(ctx, t, l.fence, n)
	if err != nil {
		return err
	}
	if prior, _ := priorOf(boxes, n); prior != domain.BoxReady || slices.Contains(h.listedPaused(t.ID), n) {
		_, err = h.sendBoxStart(ctx, t, n, prior, "", start)
	}
	return err
}

func (h *holding) listedPaused(id domain.TaskID) []domain.BoxName {
	i := slices.IndexFunc(h.listed, func(lt wire.ListedTask) bool { return lt.Task == string(id) })
	if i < 0 {
		return nil
	}
	return pausedBoxes(h.listed[i])
}

// awakeOrAsleep is the Boxes of boxes that are ready or asleep: a ready one may be falling asleep under its lock.
func awakeOrAsleep(boxes []domain.NamedBox) []domain.BoxName {
	var out []domain.BoxName
	for _, b := range boxes {
		if b.State == domain.BoxAsleep || b.State == domain.BoxReady {
			out = append(out, b.Name)
		}
	}
	return out
}
