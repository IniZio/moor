package machine

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxScreen opens a viewer on the display of the task's running Box name, carried as raw RFB bytes both ways, its input
// passed on only when steer. Closing the stream ends the viewer. A runner before ProtoBoxScreen is asked for none.
func (c *Control) BoxScreen(ctx context.Context, id domain.TaskID, name domain.BoxName, steer bool) (Stream, error) {
	host, f, err := c.boxesOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if h, ok := c.held(host); ok && h.proto < wire.ProtoBoxScreen {
		return nil, fmt.Errorf("screen of %s in Box %s: its runner speaks protocol %d, before %d, which opens it: %w: %w", id, name, h.proto, wire.ProtoBoxScreen, domain.ErrOldRunner, domain.ErrRefused)
	}
	return c.openAt(ctx, host, id, wire.KindBoxScreen, wire.BoxScreen{Fence: f, Name: name.Field(), Steer: steer}, nil)
}
