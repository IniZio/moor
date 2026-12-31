package machine

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxSSH joins a stream to the SSH server of Box name of id, a task or a running held Box, with key among its
// authorised keys, carried as raw bytes both ways. Closing the stream ends the connection. A runner before ProtoBoxSSH
// is asked for none.
func (c *Control) BoxSSH(ctx context.Context, id domain.TaskID, name domain.BoxName, key string) (Stream, error) {
	host, f, err := c.boxesOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if h, ok := c.held(host); ok && h.proto < wire.ProtoBoxSSH {
		return nil, fmt.Errorf("ssh into %s in Box %s: its runner speaks protocol %d, before %d, which carries it: %w: %w", id, name, h.proto, wire.ProtoBoxSSH, domain.ErrOldRunner, domain.ErrRefused)
	}
	st, err := c.openAt(ctx, host, id, wire.KindBoxSSH, wire.BoxSSH{Fence: f, Name: name.Field(), Key: key}, nil)
	var we *wire.Error
	if domain.IsHeldBox(id) && errors.As(err, &we) && we.Code == wire.CodeRefused && we.Msg != wire.NoLaunch {
		if b, rerr := c.heldRow(ctx, id); rerr == nil {
			return nil, fmt.Errorf("ssh into Box %s: %w", b.Key, &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("Box %s is asleep; moor box start %s wakes it.", b.Name, b.Name)})
		}
	}
	return st, err
}
