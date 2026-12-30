package machine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// BoxToStartIn is by's Box ref, its id or a name by holds, when a task by starts may work in it now, else why not: a
// domain.BoxRefusal, domain.ErrNotBoxOwner, or domain.ErrNotFound for a Box by holds none of.
func (c *Control) BoxToStartIn(ctx context.Context, by domain.Person, ref string) (domain.Box, error) {
	if c.cfg.Boxes == nil {
		return domain.Box{}, fmt.Errorf("box %q: %w", ref, domain.ErrNotFound)
	}
	b, err := c.boxOf(ctx, by, ref)
	if err != nil {
		return b, err
	}
	if err := b.StartRefusal(by); err != nil {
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
		h.takeBoxes(ctx, m)
	})
}

// takeBoxes starts each task queued in a Box on this host that the Box takes: it claims the Box, then takes the slot
// the Box holds already, so it needs none free. One the Box does not take now waits with a note, and one in a Box that
// failed or was deleted fails with why.
func (h *holding) takeBoxes(ctx context.Context, m domain.Machine) {
	if h.c.cfg.Boxes == nil || !m.RevokedAt.IsZero() || m.Update.State == domain.UpdateUpdating {
		return
	}
	h.takes.Lock()
	defer h.takes.Unlock()
	queued, err := h.c.cfg.Boxes.QueuedIn(ctx, h.id)
	if err != nil {
		h.log.Warn("tasks in Boxes not read", "err", err)
		return
	}
	for _, t := range queued {
		h.takeBox(ctx, m, t)
	}
}

func (h *holding) takeBox(ctx context.Context, m domain.Machine, t domain.Task) {
	b, err := h.c.heldRow(ctx, t.InBox)
	if err != nil {
		h.log.Warn("Box of a queued task not read", "task", t.ID, "err", err)
		return
	}
	why, never := b.Takes(t.ID)
	switch {
	case never:
		h.failQueued(ctx, t, why)
		return
	case why == "" && h.proto < wire.ProtoClaim:
		why = fmt.Sprintf("Box %s's host %s is updating its runner. The task starts once it has updated.", b.Name, cmp.Or(m.Name, string(h.id)))
		h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedForRunner, why)})
		return
	case why == "" && b.Task == "":
		why = h.claim(ctx, b, t)
	}
	if why != "" {
		h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseQueuedForMachine, why)})
		return
	}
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
