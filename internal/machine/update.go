package machine

import (
	"context"
	"errors"

	"github.com/IniZio/moor/internal/wire"
)

// offerUpdate names the portal's build once per link and notes on the row what became of it. A runner that takes
// it restarts, and its next link clears the note.
func (h *holding) offerUpdate(ctx context.Context, p Peer) {
	if h.c.cfg.Releases == nil {
		return
	}
	u, note, ok := h.c.cfg.Releases.Update(ctx, p)
	if ok {
		note = "Updating to " + u.Build
		err := call(ctx, h.link, wire.KindUpdate, u, nil)
		if err != nil && ctx.Err() != nil {
			return
		}
		if err != nil {
			note = "Not updated to " + u.Build + ": " + reasonOf(err)
		}
	}
	if err := h.c.cfg.Store.NoteUpdate(context.WithoutCancel(ctx), p.ID, note); err != nil {
		h.log.Warn("update note not recorded", "err", err)
	}
	if note != "" {
		h.log.Info("update", "build", p.Build, "note", note)
	}
}

func reasonOf(err error) string {
	var we *wire.Error
	if errors.As(err, &we) {
		return we.Msg
	}
	return err.Error()
}
