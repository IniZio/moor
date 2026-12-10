package runner

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/wire"
)

// warmSave saves the state of the launch's main Box. A repeat waits for the save under way, then is given its state.
func (r *Runner) warmSave(st Stream) error {
	var s wire.WarmSave
	if err := decode(st, &s); err != nil {
		return err
	}
	return r.onLaunch(s.Fence, func(ctx context.Context, _ *job) error {
		ws, err := r.cfg.Host.SaveWarm(ctx, s)
		if cut := cutShort(ctx); cut != nil {
			return cut
		}
		if err != nil {
			return fmt.Errorf("save the state of %s: %w", s.Task, err)
		}
		if err := r.emitParts(s.Task); err != nil {
			return err
		}
		return reply(st, wire.WarmSaveReply{State: ws})
	})
}

type warmChecked struct {
	fence wire.Fence
	key   string
	got   wire.WarmCheckReply
	err   error
}

func (r *Runner) warmCheck(st Stream) error {
	var c wire.WarmCheck
	if err := decode(st, &c); err != nil {
		return err
	}
	return r.onLaunch(c.Fence, func(ctx context.Context, j *job) error {
		if j.checked == nil || j.checked.fence != c.Fence || j.checked.key != c.Key {
			got, err := r.cfg.Host.CheckWarm(ctx, WarmCheck{WarmCheck: c, URL: r.cloneURL(c.Spec.Repo), GitCache: r.cfg.GitCache})
			if cut := cutShort(ctx); cut != nil {
				return cut
			}
			j.checked = &warmChecked{c.Fence, c.Key, got, err}
		}
		if err := j.checked.err; err != nil {
			return fmt.Errorf("check the saved state of %s: %w", c.Task, err)
		}
		return reply(st, j.checked.got)
	})
}

// onLaunch runs do under the task's op lock while the host runs the launch f. A stop of the task cuts it short, and an
// update of the runner waits for it.
func (r *Runner) onLaunch(f wire.Fence, do func(ctx context.Context, j *job) error) error {
	done, err := r.boot()
	if err != nil {
		return err
	}
	defer done()
	j := r.job(f.Task)
	ctx, end := r.cancellable(j)
	defer end()
	j.op.Lock()
	defer j.op.Unlock()
	if err := cutShort(ctx); err != nil {
		return err
	}
	h, found, err := r.held(ctx, f.Task)
	if err != nil {
		return err
	}
	if !found || h.Fence != f {
		return &wire.Error{Code: wire.CodeRefused, Msg: "the host does not run this launch of the task"}
	}
	return do(ctx, j)
}
