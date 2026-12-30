package runner

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/IniZio/moor/internal/wire"
)

// boxSSH joins the stream to the SSH server of the launch's running Box the op names, with the person's key among its
// authorised ones, and carries the connection's bytes both ways until either end goes.
func (r *Runner) boxSSH(st Stream) error {
	var s wire.BoxSSH
	if err := decode(st, &s); err != nil {
		return err
	}
	if !wire.SSHKey(s.Key) {
		return errors.Join(errBadRequest, errors.New("the key is not one ssh-ed25519 public key"))
	}
	name, err := r.runningBox(s.Fence, s.Name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	conn, err := r.cfg.Host.SSH(ctx, s.Task, name, s.Key)
	if err != nil {
		return fmt.Errorf("runner: ssh into Box %s of %s: %w", name, s.Task, err)
	}
	defer func() { _ = conn.Close() }()
	if err := reply(st, struct{}{}); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(conn, st)
		_ = conn.Close()
	}()
	_, _ = io.Copy(st, conn)
	return nil
}
