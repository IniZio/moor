package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxSSH joins a stream to the SSH server of Box name of id, a task or a running held Box, with key among its
// authorised keys, carried as raw bytes both ways. Closing the stream ends the connection. A runner before ProtoBoxSSH
// is asked for none. With resume the stream reaches the Box's ssh relay where its runner can: see wire.BoxSSH.
func (c *Control) BoxSSH(ctx context.Context, id domain.TaskID, name domain.BoxName, key string, resume bool) (Stream, error) {
	host, f, err := c.boxesOf(ctx, id)
	if err != nil {
		return nil, err
	}
	h, ok := c.held(host)
	if ok && h.proto < wire.ProtoBoxSSH {
		return nil, fmt.Errorf("ssh into %s in Box %s: its runner speaks protocol %d, before %d, which carries it: %w: %w", id, name, h.proto, wire.ProtoBoxSSH, domain.ErrOldRunner, domain.ErrRefused)
	}
	resume = resume && ok && h.proto >= wire.ProtoSSHResume
	return reachHeld(ctx, c, id, name, func() (Stream, error) {
		return c.openAt(ctx, host, id, wire.KindBoxSSH, wire.BoxSSH{Fence: f, Name: name.Field(), Key: key, Resume: resume}, nil)
	})
}
