package runner

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

// ErrUpdated is how Run ends once a new build is swapped in, for the service manager to start it.
var ErrUpdated = errors.New("runner: a new build is in place, restart to run it")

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

// update swaps in the build the portal names over the link at once, then ends Run. A boot or warm build in flight is cut:
// each step of one converges from what the host shows, a setup line runs on in its Box, and the portal asks for each
// again on the next link.
func (r *Runner) update(st Stream) error {
	var u wire.Update
	if err := decode(st, &u); err != nil {
		return err
	}
	if u.Build == r.cfg.Build {
		return reply(st, struct{}{})
	}
	if err := r.swapIn(u); err != nil {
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

// opFailed logs an op that failed. One the restart for an update cut is no failure: the portal asks again on the next link.
func (r *Runner) opFailed(op wire.Kind, err error) {
	if errors.Is(context.Cause(r.ctx), ErrUpdated) {
		r.cfg.Log.Info("cut by the restart for an update; the portal asks again on the next link", "op", op, "err", err)
		return
	}
	r.cfg.Log.Warn("op failed", "op", op, "err", err)
}

// updateFirst swaps in the build the welcome names before the link serves anything, so a deploy that brings a new build
// drops the link once. A refusal leaves the update to the offer over the link, which records why.
func (r *Runner) updateFirst(u *wire.Update) bool {
	if u == nil || u.Build == r.cfg.Build {
		return false
	}
	if err := r.swapIn(*u); err != nil {
		r.cfg.Log.Info("update left to the link", "build", u.Build, "err", err)
		return false
	}
	r.cfg.Log.Info("updated before linking, restarting", "build", u.Build)
	r.restart(ErrUpdated)
	return true
}

// swapIn stages u and swaps it in. From then on no boot starts in this process.
func (r *Runner) swapIn(u wire.Update) error {
	if r.cfg.Update == nil {
		return &wire.Error{Code: wire.CodeRefused, Msg: "this runner does not update itself"}
	}
	staged, err := r.cfg.Update(r.ctx, u)
	if err != nil {
		return &wire.Error{Code: wire.CodeRefused, Msg: err.Error()}
	}
	r.updating.Store(true)
	if err := staged.Apply(); err != nil {
		r.updating.Store(false)
		return &wire.Error{Code: wire.CodeInternal, Msg: err.Error()}
	}
	return nil
}

var errUpdating = &wire.Error{Code: wire.CodeBusy, Msg: "this host is restarting for an update"}

// boot refuses a start or warm build once an update has swapped the build: the process is about to restart, and the
// portal sends a busy one again on the next link.
func (r *Runner) boot() error {
	if r.updating.Load() {
		return errUpdating
	}
	return nil
}

func (r *Runner) linked() {
	if r.cfg.Linked != nil {
		r.cfg.Linked()
	}
}
