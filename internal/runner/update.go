package runner

import (
	"errors"
	"io"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// ErrUpdated is how Run ends once a new build is swapped in, for the service manager to start it.
var ErrUpdated = errors.New("runner: a new build is in place, restart to run it")

const defaultBootWait = 2 * time.Minute

// closeWait bounds how long an update waits for the portal to close the stream it answered.
const closeWait = 5 * time.Second

// awaitClose waits until the opener closes st, which it does once it has the reply. The restart after an update ends
// the link, and a link that ends while the opener still waits on its own request's write fails the call, though the
// runner took it. A link that drops, or an opener that keeps the stream open, ends the wait at wait.
func awaitClose(st Stream, wait time.Duration) {
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, st)
		close(done)
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

// Staged is a checked build beside the running one. Apply swaps it in. Discard removes it.
type Staged struct {
	Apply   func() error
	Discard func()
}

// update swaps the build the portal names over the link in once no boot or warm build is in flight, then ends Run. One
// still in flight after the wait keeps this build, so neither is cut midway: the portal names the build again later.
func (r *Runner) update(st Stream) error {
	var u wire.Update
	if err := decode(st, &u); err != nil {
		return err
	}
	if u.Build == r.cfg.Build {
		return reply(st, struct{}{})
	}
	if err := r.swapIn(u, r.cfg.BootWait); err != nil {
		return err
	}
	if err := reply(st, struct{}{}); err != nil {
		r.cfg.Log.Warn("update reply", "err", err)
	}
	awaitClose(st, closeWait)
	_ = st.Close()
	r.cfg.Log.Info("updated, restarting", "build", u.Build)
	r.restart(ErrUpdated)
	return nil
}

// updateFirst swaps in the build the welcome names before the link serves anything, so a deploy that brings a new build
// drops the link once. It waits for no boot, since the machine has no link meanwhile: a boot in flight or a refusal
// leaves the update to the offer over the link, which waits for the boot and records why.
func (r *Runner) updateFirst(u *wire.Update) bool {
	if u == nil || u.Build == r.cfg.Build {
		return false
	}
	if err := r.swapIn(*u, 0); err != nil {
		r.cfg.Log.Info("update left to the link", "build", u.Build, "err", err)
		return false
	}
	r.cfg.Log.Info("updated before linking, restarting", "build", u.Build)
	r.restart(ErrUpdated)
	return true
}

// swapIn stages u and swaps it in once the boots in flight end within wait. On success no boot starts again.
func (r *Runner) swapIn(u wire.Update, wait time.Duration) error {
	if r.cfg.Update == nil {
		return &wire.Error{Code: wire.CodeRefused, Msg: "this runner does not update itself"}
	}
	staged, err := r.cfg.Update(r.ctx, u)
	if err != nil {
		return &wire.Error{Code: wire.CodeRefused, Msg: err.Error()}
	}
	r.updating.Store(true)
	if !r.bootsDone(wait) {
		r.updating.Store(false)
		staged.Discard()
		return &wire.Error{Code: wire.CodeBusy, Msg: "a task was still booting or a warm build running after " + wait.String() + ", so the build stays"}
	}
	if err := staged.Apply(); err != nil {
		r.boots.Unlock()
		r.updating.Store(false)
		return &wire.Error{Code: wire.CodeInternal, Msg: err.Error()}
	}
	return nil
}

// bootsDone takes the boots lock, so no boot or warm build starts after it, and keeps it until the process ends.
func (r *Runner) bootsDone(wait time.Duration) bool {
	deadline := time.Now().Add(wait)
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

var errUpdating = &wire.Error{Code: wire.CodeBusy, Msg: "this machine is restarting for an update"}

// boot holds off an update until the start or warm build that calls it ends, through the release it gives. Once an
// update waits or has swapped the build, none begins: blocking would hold the process from its restart.
func (r *Runner) boot() (func(), error) {
	if r.updating.Load() || !r.boots.TryRLock() {
		return nil, errUpdating
	}
	return r.boots.RUnlock, nil
}

func (r *Runner) linked() {
	if r.cfg.Linked != nil {
		r.cfg.Linked()
	}
}
