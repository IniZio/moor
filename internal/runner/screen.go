package runner

import (
	"context"
	"fmt"
	"io"

	"github.com/IniZio/moor/internal/wire"
)

// boxScreen opens a viewer on the display of the launch's running Box the op names and carries its bytes both ways until
// either end goes, which ends the viewer.
func (r *Runner) boxScreen(st Stream) error {
	var s wire.BoxScreen
	if err := decode(st, &s); err != nil {
		return err
	}
	name, err := r.runningBox(s.Fence, s.Name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	screen, err := r.cfg.Host.Screen(ctx, s.Task, name, s.Steer)
	if err != nil {
		return fmt.Errorf("runner: screen of Box %s of %s: %w", name, s.Task, err)
	}
	defer func() {
		if err := screen.Close(); err != nil {
			r.cfg.Log.Warn("end a screen viewer", "task", s.Task, "box", name, "err", err)
		}
	}()
	if err := reply(st, struct{}{}); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(screen, st)
		_ = screen.Close()
	}()
	_, _ = io.Copy(st, screen)
	return nil
}
