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

// offerOnLink offers the runner what it takes once per link: the update first, since a runner that takes it restarts
// and is told the images on its next link, then the images to fetch.
func (h *holding) offerOnLink(ctx context.Context, p Peer) {
	h.offerUpdate(ctx, p)
	h.offerImages(ctx)
}

// offerImages names the operator's task images, so a runner that is new or just updated fetches the ones it lacks before
// a task start needs them. A runner that does not know the op is left as it is. Its answer, the Box image's content,
// is recorded, and a change sweeps the warm keys.
func (h *holding) offerImages(ctx context.Context) {
	im := h.c.cfg.Images
	if im == (wire.Images{}) {
		return
	}
	var reply wire.ImagesReply
	if err := call(ctx, h.link, wire.KindImages, im, &reply); err != nil {
		if ctx.Err() == nil && !errors.Is(err, &wire.Error{Code: wire.CodeUnknownOp}) {
			h.log.Warn("images not offered", "err", err)
		}
		return
	}
	changed, err := h.c.cfg.Store.NoteBox(context.WithoutCancel(ctx), h.id, im.Box, reply.Box)
	if err != nil {
		h.log.Warn("Box image content not recorded", "err", err)
	}
	if changed && h.c.cfg.Warm != nil {
		h.log.Info("Box image content", "image", im.Box, "content", reply.Box)
		h.c.cfg.Warm.Soon()
	}
}

func reasonOf(err error) string {
	var we *wire.Error
	if errors.As(err, &we) {
		return we.Msg
	}
	return err.Error()
}
