package runner

import (
	"fmt"

	"github.com/IniZio/moor/internal/wire"
)

// down removes the task's containers when ok says so of what the host holds. It first cuts short the start or Box start
// under way, which would hold the op lock for minutes.
//
// The stop and the op lock end before the answer goes out: a caller that sends its next op on the answer must find
// the task no longer stopping, so that op meets the host without the task rather than a cut it was never owed.
func (r *Runner) down(st Stream, task string, ok func(Held) bool) error {
	if err := r.takeDown(task, ok); err != nil {
		return err
	}
	return reply(st, struct{}{})
}

func (r *Runner) takeDown(task string, ok func(Held) bool) error {
	j := r.job(task)
	if h, found, err := r.held(r.ctx, task); err == nil && found && ok(h) {
		defer r.stop(j)()
	}
	j.op.Lock()
	defer j.op.Unlock()
	h, found, err := r.held(r.ctx, task)
	if err != nil {
		return err
	}
	if found && ok(h) {
		r.unwatch(task)
		r.forgetHeld(j, task)
		r.forgetTurns(j, task)
		r.land(j, wire.Fence{})
		if err := r.cfg.Host.Down(r.ctx, h.Fence); err != nil {
			return fmt.Errorf("runner: down %s: %w", task, err)
		}
		r.goneExecs(task)
		r.forgetExecs(j)
		for _, p := range h.Parts {
			r.hub.emit(wire.TaskWatchLine{Fence: h.Fence, Part: p.Name, State: Removed})
		}
	}
	return nil
}
