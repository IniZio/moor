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
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if h, ok := c.held(t.Runner); ok && h.proto < wire.ProtoBoxScreen {
		return nil, fmt.Errorf("screen of %s in Box %s: its runner speaks protocol %d, before %d, which opens it: %w: %w", id, name, h.proto, wire.ProtoBoxScreen, domain.ErrOldRunner, domain.ErrRefused)
	}
	return c.openOn(ctx, t, wire.KindBoxScreen, wire.BoxScreen{Fence: fenceOf(t), Name: name.Field(), Steer: steer}, nil)
}
