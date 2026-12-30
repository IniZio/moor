package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxExec asks the runner of a running task to start command in its Box name, and gives the exec's number and the files
// the desk reads its output and exit code from. The runner refuses a Box the task never made or that is stopped.
func (c *Control) BoxExec(ctx context.Context, id domain.TaskID, name domain.BoxName, command string) (wire.BoxExecStarted, error) {
	var out wire.BoxExecStarted
	h, t, l, err := c.execHolder(ctx, id)
	if err != nil {
		return out, err
	}
	if err := h.savingRefusal(ctx, t); err != nil {
		return out, err
	}
	if err := call(ctx, h.link, wire.KindBoxExec, wire.BoxExec{Fence: l.fence, Name: name.Field(), Command: command, Dir: t.BoxDir()}, &out); err != nil {
		return out, fmt.Errorf("exec in Box %s of %s: %w", name, id, err)
	}
	return out, nil
}

// BoxExecWait waits up to seconds for exec n of the task's Box name to end, and gives how it stands then: ended, gone
// when its Box restarted while it ran, or still running.
func (c *Control) BoxExecWait(ctx context.Context, id domain.TaskID, name domain.BoxName, n, seconds int) (wire.BoxExecResult, error) {
	var out wire.BoxExecResult
	h, _, l, err := c.execHolder(ctx, id)
	if err != nil {
		return out, err
	}
	if err := call(ctx, h.link, wire.KindBoxExecWait, wire.BoxExecWait{Fence: l.fence, Name: name.Field(), N: n, WaitSeconds: seconds}, &out); err != nil {
		return out, fmt.Errorf("wait for exec %d in Box %s of %s: %w", n, name, id, err)
	}
	return out, nil
}

// BoxExecKill asks the runner to stop exec n of the task's Box name with every process it started, and gives how it
// ended, as BoxExecWait does. An exec that already ended is given as it stands.
func (c *Control) BoxExecKill(ctx context.Context, id domain.TaskID, name domain.BoxName, n int) (wire.BoxExecResult, error) {
	var out wire.BoxExecResult
	h, _, l, err := c.execHolder(ctx, id)
	if err != nil {
		return out, err
	}
	if err := call(ctx, h.link, wire.KindBoxExecKill, wire.BoxExecKill{Fence: l.fence, Name: name.Field(), N: n}, &out); err != nil {
		return out, fmt.Errorf("kill exec %d in Box %s of %s: %w", n, name, id, err)
	}
	return out, nil
}

func (c *Control) execHolder(ctx context.Context, id domain.TaskID) (*holding, domain.Task, boxLaunch, error) {
	h, err := c.holder(ctx, id)
	if err != nil {
		return nil, domain.Task{}, boxLaunch{}, err
	}
	if h.proto < wire.ProtoBoxExec {
		return nil, domain.Task{}, boxLaunch{}, fmt.Errorf("box of %s: its runner speaks protocol %d, before %d, which runs commands in a Box: %w: %w", id, h.proto, wire.ProtoBoxExec, domain.ErrOldRunner, domain.ErrRefused)
	}
	t, l, err := h.launchHere(ctx, id)
	return h, t, l, err
}
