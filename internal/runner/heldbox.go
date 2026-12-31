package runner

import (
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/wire"
)

// boxMake brings up a held Box under its fence's op lock, as a start does, so a make sent again joins the parts it made.
// It then checks out the make's repositories and runs its setup line as a start in the Box does, so a task on that
// repository later finds the tree kept. A failed line refuses the make with the line and its last lines.
func (r *Runner) boxMake(st Stream) error {
	var m wire.BoxMake
	if err := decode(st, &m); err != nil {
		return err
	}
	if err := r.boot(); err != nil {
		return err
	}
	j := r.job(m.Task)
	ctx, end := r.cancellable(j)
	defer end()
	j.op.Lock()
	defer j.op.Unlock()
	if err := cutShort(ctx); err != nil {
		return err
	}
	if _, err := r.admit(ctx, j, m.Fence); err != nil {
		return err
	}
	box := Box{Fence: m.Fence, Proxies: m.Proxies, Held: true}
	if m.Images != nil {
		box.Images = *m.Images
	}
	if err := r.cfg.Host.Up(ctx, box); err != nil {
		return fmt.Errorf("runner: make Box %s: %w", m.Task, err)
	}
	_, err := r.checkOutIn(ctx, j, heldStart(m))
	if se := (*setupError)(nil); errors.As(err, &se) {
		return &wire.Error{Code: wire.CodeRefused, Msg: se.Error()}
	}
	if err != nil {
		return err
	}
	return reply(st, wire.BoxMakeReply{})
}

// heldStart is the start in the held Box m makes that checks out m's repositories and sets up its own.
func heldStart(m wire.BoxMake) wire.TaskStart {
	in := m.Fence
	return wire.TaskStart{Fence: m.Fence, In: &in, Repo: m.Repo, Setup: m.Setup, Prefetch: true, Repos: m.Repos, Proxies: m.Proxies, Images: m.Images, Git: m.Git}
}
