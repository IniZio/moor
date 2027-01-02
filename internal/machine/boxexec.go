package machine

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxExec asks the runner of a running task to start command in its Box name, and gives the exec's number and the files
// the desk reads its output and exit code from. The runner refuses a Box the task never made or that is stopped. A start
// that came to no answer on a runner before ProtoExecToken is a domain.ErrNoExecToken, and a repeat is not sent to one.
func (c *Control) BoxExec(ctx context.Context, id domain.TaskID, name domain.BoxName, start domain.ExecStart) (wire.BoxExecStarted, error) {
	var out wire.BoxExecStarted
	h, t, f, err := c.execHolder(ctx, id)
	if err != nil {
		return out, err
	}
	ask := wire.BoxExec{Fence: f, Name: name.Field(), Command: start.Command, Dir: t.BoxDir()}
	keeps := h.proto >= wire.ProtoExecToken
	switch {
	case keeps:
		ask.Token = start.Token
	case start.Repeat:
		return out, fmt.Errorf("exec in Box %s of %s: its runner speaks protocol %d, before %d: %w", name, id, h.proto, wire.ProtoExecToken, domain.ErrNoExecToken)
	}
	if err := h.savingRefusal(ctx, t); err != nil {
		return out, err
	}
	return reachHeld(ctx, c, id, name, func() (wire.BoxExecStarted, error) {
		if err := call(ctx, h.link, wire.KindBoxExec, ask, &out); err != nil {
			if !keeps {
				err = fmt.Errorf("%w: %w", domain.ErrNoExecToken, err)
			}
			return out, fmt.Errorf("exec in Box %s of %s: %w", name, id, err)
		}
		return out, nil
	})
}

// BoxExecWait waits up to seconds for exec n of the task's Box name to end, and gives how it stands then: ended, gone
// when its Box restarted while it ran, or still running.
func (c *Control) BoxExecWait(ctx context.Context, id domain.TaskID, name domain.BoxName, n, seconds int) (wire.BoxExecResult, error) {
	var out wire.BoxExecResult
	h, _, f, err := c.execHolder(ctx, id)
	if err != nil {
		return out, err
	}
	if err := call(ctx, h.link, wire.KindBoxExecWait, wire.BoxExecWait{Fence: f, Name: name.Field(), N: n, WaitSeconds: seconds}, &out); err != nil {
		return out, fmt.Errorf("wait for exec %d in Box %s of %s: %w", n, name, id, err)
	}
	return out, nil
}

// BoxExecKill asks the runner to stop exec n of the task's Box name with every process it started, and gives how it
// ended, as BoxExecWait does. An exec that already ended is given as it stands.
func (c *Control) BoxExecKill(ctx context.Context, id domain.TaskID, name domain.BoxName, n int) (wire.BoxExecResult, error) {
	var out wire.BoxExecResult
	h, _, f, err := c.execHolder(ctx, id)
	if err != nil {
		return out, err
	}
	if err := call(ctx, h.link, wire.KindBoxExecKill, wire.BoxExecKill{Fence: f, Name: name.Field(), N: n}, &out); err != nil {
		return out, fmt.Errorf("kill exec %d in Box %s of %s: %w", n, name, id, err)
	}
	return out, nil
}

// execHolder is the link and launch that run the Boxes of id, a task's or a held Box's, and the task, which is none for
// a held Box no task works in.
func (c *Control) execHolder(ctx context.Context, id domain.TaskID) (*holding, domain.Task, wire.Fence, error) {
	host, f, err := c.boxesOf(ctx, id)
	if err != nil {
		return nil, domain.Task{}, wire.Fence{}, err
	}
	h, ok := c.held(host)
	if !ok {
		return nil, domain.Task{}, wire.Fence{}, fmt.Errorf("box of %s: the link moved off this replica: %w", id, domain.ErrLinkMoving)
	}
	if h.proto < wire.ProtoBoxExec {
		return nil, domain.Task{}, wire.Fence{}, fmt.Errorf("box of %s: its runner speaks protocol %d, before %d, which runs commands in a Box: %w: %w", id, h.proto, wire.ProtoBoxExec, domain.ErrOldRunner, domain.ErrRefused)
	}
	t, err := c.cfg.Store.Load(ctx, id)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return h, domain.Task{}, f, nil
	case err != nil:
		return nil, t, f, fmt.Errorf("box of %s: %w", id, err)
	case !t.State.HasSession():
		return nil, t, f, fmt.Errorf("box of %s: the task is no longer running here: %w", id, domain.ErrNoSession)
	}
	if err := c.slotGivenUp(ctx, t); err != nil {
		return nil, t, f, fmt.Errorf("box of %s: %w", id, err)
	}
	return h, t, f, nil
}
