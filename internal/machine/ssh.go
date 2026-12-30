package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxSSH joins a stream to the SSH server of the task's running Box name, with key among its authorised keys, carried
// as raw bytes both ways. Closing the stream ends the connection. A runner before ProtoBoxSSH is asked for none.
func (c *Control) BoxSSH(ctx context.Context, id domain.TaskID, name domain.BoxName, key string) (Stream, error) {
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if h, ok := c.held(t.Runner); ok && h.proto < wire.ProtoBoxSSH {
		return nil, fmt.Errorf("ssh into %s in Box %s: its runner speaks protocol %d, before %d, which carries it: %w: %w", id, name, h.proto, wire.ProtoBoxSSH, domain.ErrOldRunner, domain.ErrRefused)
	}
	return c.openOn(ctx, t, wire.KindBoxSSH, wire.BoxSSH{Fence: fenceOf(t), Name: name.Field(), Key: key}, nil)
}
