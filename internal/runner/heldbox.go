package runner

import (
	"fmt"

	"github.com/IniZio/moor/internal/wire"
)

// boxMake brings up a held Box under its fence's op lock, as a start does, so a make sent again joins the parts it made.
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
	return reply(st, wire.BoxMakeReply{})
}
