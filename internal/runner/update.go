package runner

import (
	"errors"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// ErrUpdated is how Run ends once a new build is swapped in, for the service manager to start it.
var ErrUpdated = errors.New("runner: a new build is in place, restart to run it")

const defaultBootWait = 2 * time.Minute

// Staged is a checked build beside the running one. Apply swaps it in. Discard removes it.
type Staged struct {
	Apply   func() error
	Discard func()
}

// update swaps the named build in once no boot or warm build is in flight, then ends Run. One still in flight after the
// wait keeps this build, so neither is cut midway: the portal names the build again on the next link.
func (r *Runner) update(st Stream) error {
	var u wire.Update
	if err := decode(st, &u); err != nil {
		return err
	}
	if u.Build == r.cfg.Build {
		return reply(st, struct{}{})
	}
	if r.cfg.Update == nil {
		return &wire.Error{Code: wire.CodeRefused, Msg: "this runner does not update itself"}
	}
	staged, err := r.cfg.Update(r.ctx, u)
	if err != nil {
		return &wire.Error{Code: wire.CodeRefused, Msg: err.Error()}
	}
	if !r.bootsDone() {
		staged.Discard()
		return &wire.Error{Code: wire.CodeBusy, Msg: "a task was still booting or a warm build running after " + r.cfg.BootWait.String() + ", so the build stays"}
	}
	if err := staged.Apply(); err != nil {
		r.boots.Unlock()
		return &wire.Error{Code: wire.CodeInternal, Msg: err.Error()}
	}
	if err := reply(st, struct{}{}); err != nil {
		r.cfg.Log.Warn("update reply", "err", err)
	}
	_ = st.Close()
	r.cfg.Log.Info("updated, restarting", "build", u.Build)
	r.restart(ErrUpdated)
	return nil
}

// bootsDone takes the boots lock, so no boot or warm build starts after it, and keeps it until the process ends.
func (r *Runner) bootsDone() bool {
	deadline := time.Now().Add(r.cfg.BootWait)
	for !r.boots.TryLock() {
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-r.ctx.Done():
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	return true
}

func (r *Runner) linked() {
	if r.cfg.Linked != nil {
		r.cfg.Linked()
	}
}
