package runner

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/IniZio/moor/internal/domain"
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
	conn, err := r.cfg.Host.SSH(ctx, s.Task, name, s.Key, s.Resume)
	if err != nil {
		return fmt.Errorf("runner: ssh into Box %s of %s: %w", name, s.Task, err)
	}
	defer r.carrySSH(s.Task, name, conn)()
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

// carrySSH notes conn as an ssh connection into the task's Box name until the end it gives, which closes it.
func (r *Runner) carrySSH(task string, name domain.BoxName, conn io.Closer) func() {
	j := r.job(task)
	r.mu.Lock()
	if j.sshs == nil {
		j.sshs = map[io.Closer]domain.BoxName{}
	}
	j.sshs[conn] = name
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(j.sshs, conn)
		r.mu.Unlock()
		_ = conn.Close()
	}
}

// endSSH closes every ssh connection carried into the task's Box name, so the far end sees it closed and not frozen.
func (r *Runner) endSSH(task string, name domain.BoxName) {
	j := r.job(task)
	r.mu.Lock()
	var gone []io.Closer
	for conn, box := range j.sshs {
		if box == name {
			gone = append(gone, conn)
		}
	}
	r.mu.Unlock()
	for _, conn := range gone {
		_ = conn.Close()
	}
}
