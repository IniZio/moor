package machine

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// boxLaunch is the host and launch under which the Boxes of a task are reached. Lent is the held Box the task works
// in, which it uses as its main Box but may not stop, sleep or add to; nil for a task with Boxes of its own.
type boxLaunch struct {
	host  domain.RunnerID
	fence wire.Fence
	lent  *domain.Box
}

// onlyLent refuses a second, named or fresh Box to a task that works in a held Box.
const onlyLent = "A task started in a held Box works in that Box only."

// boxLaunchOf is where the Boxes of t are reached: the held Box it was started in while that Box's row names it, and
// its own launch for a task started in none. One whose Box was given back reaches no Box at all.
func (c *Control) boxLaunchOf(ctx context.Context, t domain.Task) (boxLaunch, error) {
	if t.InBox == "" {
		return boxLaunch{host: t.Runner, fence: fenceOf(t)}, nil
	}
	b, err := c.heldRow(ctx, t.InBox)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return boxLaunch{}, notHeld("a Box")
	case err != nil:
		return boxLaunch{}, err
	case b.Task != t.ID:
		return boxLaunch{}, notHeld("Box " + string(b.Name))
	}
	return boxLaunch{host: b.Host, fence: heldFence(b.Key), lent: &b}, nil
}

func notHeld(box string) error {
	return &wire.Error{Code: wire.CodeRefused, Msg: "This task worked in " + box + ", which it no longer holds."}
}

// boxesOf is the host and launch that run the Boxes of id: a task's as boxLaunchOf finds them, or a held Box's own.
func (c *Control) boxesOf(ctx context.Context, id domain.TaskID) (domain.RunnerID, wire.Fence, error) {
	if domain.IsHeldBox(id) && c.cfg.Boxes != nil {
		return c.launchOf(ctx, id)
	}
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return "", wire.Fence{}, err
	}
	l, err := c.boxLaunchOf(ctx, t)
	return l.host, l.fence, err
}

// launchHere is the running task id with where its Boxes are reached, which must be this link's host.
func (h *holding) launchHere(ctx context.Context, id domain.TaskID) (domain.Task, boxLaunch, error) {
	t, err := h.runningHere(ctx, id)
	if err != nil {
		return t, boxLaunch{}, err
	}
	l, err := h.c.boxLaunchOf(ctx, t)
	if err == nil && l.host != h.id {
		err = fmt.Errorf("box of %s: its Box is on host %s: %w", id, l.host, domain.ErrNoSession)
	}
	return t, l, err
}

// startLent starts Box name of t, which works in the held Box b: main is b, woken when it sleeps, and no other is made.
func (h *holding) startLent(ctx context.Context, t domain.Task, b domain.Box, name domain.BoxName, fresh bool) (BoxOutcome, error) {
	if name != domain.MainBox || fresh {
		return BoxOutcome{Result: BoxStartFailed, Reason: onlyLent}, nil
	}
	out := BoxOutcome{Result: BoxWasRunning}
	if b.State != domain.HeldBoxRunning {
		err := h.c.WakeBox(ctx, b.Key)
		var refused domain.BoxRefusal
		switch {
		case errors.As(err, &refused):
			return BoxOutcome{Result: BoxStartFailed, Reason: string(refused)}, nil
		case err != nil:
			return BoxOutcome{}, err
		}
		out.Result = BoxStartedNow
	}
	boxes, err := h.boxStates(ctx, t)
	if err != nil {
		return BoxOutcome{}, err
	}
	prior, _ := priorOf(boxes, name)
	if !prior.Made() {
		return h.setUpLent(ctx, t, b, name, prior, out)
	}
	if prior != domain.BoxReady {
		h.boxMoved(ctx, t, name, domain.BoxReady, "")
	}
	return out, nil
}

// setUpLent sends t's first start in the held Box b the setup line, as a Box's first start carries it, and marks main ready.
func (h *holding) setUpLent(ctx context.Context, t domain.Task, b domain.Box, name domain.BoxName, prior domain.BoxState, out BoxOutcome) (BoxOutcome, error) {
	line, failed, err := h.firstLine(ctx, t, name, false)
	if failed != nil || err != nil {
		return *failed, err
	}
	said := domain.BoxHolder{Name: b.Name}.Said(string(b.Owner))
	if line == "" {
		h.boxMoved(ctx, t, name, domain.BoxReady, said)
		return out, nil
	}
	if prior != domain.BoxStarting {
		h.boxMoved(ctx, t, name, domain.BoxStarting, "")
	}
	spec, in := h.freshSpec(ctx, t), heldFence(b.Key)
	spec.Setup = line
	set, err := h.sendBoxStart(ctx, t, name, prior, said, wire.BoxStart{Fence: fenceOf(t), In: &in, Spec: &spec})
	if set.Result == BoxWasRunning {
		set.Result = out.Result
	}
	return set, err
}

// notTheTasks refuses a task's stop of the held Box b it works in, which is its owner's to stop.
func notTheTasks(b domain.Box) error {
	return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("Box %s belongs to %s, so this task cannot stop it.", b.Name, b.Owner)}
}

// workedIn refuses a person's delete or sleep of the held Box b while a task works in it.
func workedIn(b domain.Box) error {
	if b.Task == "" {
		return nil
	}
	return domain.BoxRefusal(fmt.Sprintf("Box %s has task %s working in it. End task %s first, or wait for it to end.", b.Name, b.Task, b.Task))
}
