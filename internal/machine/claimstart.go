package machine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// BoxToStartIn is by's Box ref, its id or a name by holds, when a task by starts may work in it now, or with wait queues
// behind the task working in it, else why not: a domain.BoxRefusal, domain.ErrNotBoxOwner, or domain.ErrNotFound for a
// Box by holds none of.
func (c *Control) BoxToStartIn(ctx context.Context, by domain.Person, ref string, wait bool) (domain.Box, error) {
	if c.cfg.Boxes == nil {
		return domain.Box{}, fmt.Errorf("box %q: %w", ref, domain.ErrNotFound)
	}
	b, err := c.BoxOf(ctx, by, ref)
	if err != nil {
		return b, err
	}
	if err := b.Claimable(by, wait); err != nil {
		return b, err //nolint:wrapcheck // its error is the sentence a person reads
	}
	m, err := c.cfg.Store.Machine(ctx, b.Host)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return b, fmt.Errorf("host of Box %s: %w", b.Key, err)
	}
	if m.Room != nil && m.Room.Proto < wire.ProtoClaim {
		return b, domain.BoxRefusal(fmt.Sprintf("Box %s's host %s is updating its runner. Start the task once it has updated.", b.Name, cmp.Or(m.Name, string(b.Host))))
	}
	return b, nil
}

// TakeBoxes has this copy, when it holds host's link, start the tasks queued in the host's Boxes now, beside the
// request, so a start in a Box waits for no tick. Another copy's next pass does it otherwise.
func (c *Control) TakeBoxes(ctx context.Context, host domain.RunnerID) {
	h, ok := c.held(host)
	if !ok {
		return
	}
	ctx = context.WithoutCancel(ctx)
	h.wg.Go(func() {
		m, err := c.cfg.Store.Machine(ctx, host)
		if err != nil {
			h.log.Warn("tasks in Boxes not taken: host not read", "err", err)
			return
		}
		_ = h.takeBoxes(ctx, m)
	})
}

// takeBoxes starts each task queued in a Box on this host that the Box takes: it claims the Box, then takes the slot
// the Box holds already, so it needs none free. One the Box does not take now waits with a note, and one in a Box that
// failed or was deleted fails with why. It gives the tasks whose claimed Box is asleep, whose wake needs a free slot.
func (h *holding) takeBoxes(ctx context.Context, m domain.Machine) []wakeLine {
	if h.c.cfg.Boxes == nil || !m.RevokedAt.IsZero() || m.Update.State == domain.UpdateUpdating {
		return nil
	}
	h.takes.Lock()
	defer h.takes.Unlock()
	queued, err := h.c.cfg.Boxes.QueuedIn(ctx, h.id)
	if err != nil {
		h.log.Warn("tasks in Boxes not read", "err", err)
		return nil
	}
	var wakes []wakeLine
	for _, t := range queued {
		if b, asleep := h.takeBox(ctx, m, t); asleep {
			wakes = append(wakes, wakeLine{t: t, box: b.Name})
		}
	}
	return wakes
}

// takeBox starts t in its Box once t holds it, or says it holds the Box asleep.
func (h *holding) takeBox(ctx context.Context, m domain.Machine, t domain.Task) (domain.Box, bool) {
	b, err := h.c.heldRow(ctx, t.InBox)
	if err != nil {
		h.log.Warn("Box of a queued task not read", "task", t.ID, "err", err)
		return b, false
	}
	why, never := b.Takes(t.ID)
	switch {
	case never:
		h.failQueued(ctx, t, why)
		return b, false
	case why == "" && h.proto < wire.ProtoClaim:
		why = fmt.Sprintf("Box %s's host %s is updating its runner. The task starts once it has updated.", b.Name, cmp.Or(m.Name, string(h.id)))
		h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedForRunner, why)})
		return b, false
	case why == "" && b.Task == "":
		why = h.claim(ctx, b, t)
	}
	switch {
	case why != "":
		h.noteQueued(ctx, t, why)
	case b.State == domain.HeldBoxAsleep:
		return b, true
	default:
		h.startIn(ctx, t)
	}
	return b, false
}

func (h *holding) noteQueued(ctx context.Context, t domain.Task, why string) {
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedForMachine, why)})
}

// wakeIn wakes the asleep Box t holds, by the one wake path and in the slot the pass kept for it, then starts t in it.
// A wake the host refuses fails t with why; the next pass gives the Box back. One the host did not do leaves t queued
// in the Box it still holds, with a note, for the next pass.
func (h *holding) wakeIn(ctx context.Context, w wakeLine) {
	err := h.c.wake(ctx, w.t.InBox, wakeQueued)
	var refused domain.BoxRefusal
	switch {
	case errors.As(err, &refused):
		h.failQueued(ctx, w.t, string(refused))
	case err != nil:
		h.log.Info("Box of a queued task not woken", "task", w.t.ID, "err", err)
		h.noteQueued(ctx, w.t, fmt.Sprintf("Box %s did not wake this time, as its host did not start it. The task starts once the Box wakes.", w.box))
	default:
		h.startIn(ctx, w.t)
	}
}

// startIn takes the slot of the Box t holds and starts t in it.
func (h *holding) startIn(ctx context.Context, t domain.Task) {
	out, err := h.c.cfg.Tasks.Report(ctx, t.ID, task.Report{Kind: task.SlotTaken, Runner: h.id})
	if err != nil || len(out.Events) == 0 {
		h.log.Info("not claimed", "task", t.ID, "err", err)
		return
	}
	h.launch(ctx, out.Task)
}

// claim gives b to t, or says what took it first.
func (h *holding) claim(ctx context.Context, b domain.Box, t domain.Task) string {
	if h.c.cfg.Boxes.ClaimBox(ctx, b.Key, t.ID, h.c.cfg.Clock.Now()) == nil {
		return ""
	}
	cur, err := h.c.heldRow(ctx, t.InBox)
	if err != nil {
		return "Box " + string(b.Name) + " could not be read, so this task waits for it."
	}
	why, _ := cur.Takes(t.ID)
	return why
}

// failQueued fails a queued task with why, through the start it can no longer make.
func (h *holding) failQueued(ctx context.Context, t domain.Task, why string) {
	out, err := h.c.cfg.Tasks.Report(ctx, t.ID, task.Report{Kind: task.SlotTaken, Runner: h.id})
	if err != nil || len(out.Events) == 0 {
		h.log.Info("not failed", "task", t.ID, "err", err)
		return
	}
	h.report(ctx, t.ID, task.Report{Kind: task.PartFailed, Run: out.Task.Run, Text: why})
}

// up reports the parts of t up. The Box a person lent it is noted first, as a running agent may use its Box at once.
func (h *holding) up(ctx context.Context, t domain.Task) {
	if t.InBox != "" {
		h.lentReady(ctx, t)
	}
	h.report(ctx, t.ID, task.Report{Kind: task.PartsUp, Run: t.Run, Text: h.upText()})
}

// sessionUp is up for a launch whose session the runner told, which can come before the reply to its start.
func (h *holding) sessionUp(ctx context.Context, l wire.TaskWatchLine) {
	t, err := h.c.cfg.Store.Load(ctx, domain.TaskID(l.Task))
	if err != nil {
		h.log.Warn("task of a session not read", "task", l.Task, "err", err)
	}
	if err != nil || t.State != domain.Starting || t.Run != l.Run {
		t = domain.Task{ID: domain.TaskID(l.Task), Run: l.Run}
	}
	h.up(ctx, t)
}

// lentReady notes once a run that the main Box of t, which started in a held Box, is that Box, up as the task starts.
func (h *holding) lentReady(ctx context.Context, t domain.Task) {
	b, err := h.c.heldRow(ctx, t.InBox)
	if err != nil {
		h.log.Warn("Box of a started task not read", "task", t.ID, "err", err)
		return
	}
	boxes, err := h.boxStates(ctx, t)
	if prior, _ := priorOf(boxes, domain.MainBox); err == nil && prior != domain.BoxReady {
		h.boxMoved(ctx, t, domain.MainBox, domain.BoxReady, domain.BoxHolder{Name: b.Name}.Said(string(b.Owner)))
	}
}

// GivenBack waits until the held Box t worked in names it no more, as its host's give-back leaves it, or ctx ends: the
// desk goes before the Box is free, as both share the Box's launch. A task in no Box, or one given back, waits for none.
func (c *Control) GivenBack(ctx context.Context, t domain.Task) {
	tick := time.NewTicker(c.cfg.Tick)
	defer tick.Stop()
	for t.InBox != "" {
		if b, err := c.heldRow(ctx, t.InBox); err != nil || b.Task != t.ID {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// giveBoxesBack frees each Box on this host whose task no longer lives, once its launch is released: its desk, desk
// proxy and own networks and volumes, never the Box's. Each step is safe to repeat on a later pass.
func (h *holding) giveBoxesBack(ctx context.Context, listed []wire.ListedTask) error {
	boxes, err := h.heldOn(ctx)
	errs := []error{err}
	for _, b := range boxes {
		if b.Task != "" {
			errs = append(errs, h.giveBack(ctx, b, listed))
		}
	}
	return errors.Join(errs...)
}

func (h *holding) giveBack(ctx context.Context, b domain.Box, listed []wire.ListedTask) error {
	t, err := h.c.cfg.Store.Load(ctx, b.Task)
	switch {
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return fmt.Errorf("task of Box %s: %w", b.Key, err)
	case err == nil && t.State.Live():
		return nil
	}
	if i := slices.IndexFunc(listed, func(lt wire.ListedTask) bool { return lt.Task == string(b.Task) }); i >= 0 {
		if !h.mayGo(ctx, t, listed[i].Fence, true) {
			return nil
		}
		if err := tickCall(ctx, h.link, wire.KindTaskRelease, wire.TaskRelease{Task: string(b.Task)}, nil); err != nil {
			return err
		}
	}
	if err := h.c.cfg.Boxes.FreeBox(ctx, b.Key, b.Task, h.c.cfg.Clock.Now()); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err //nolint:wrapcheck // the store names the Box
	}
	return nil
}
