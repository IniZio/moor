package machine

import (
	"context"
	"errors"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// offerUpdate names the portal's build once per link and records on the row where it stands. The row says updating
// before the offer goes out, since the runner answers only once it has waited for the starts in flight and swapped. A
// runner that takes it restarts, and its next link clears the row; one that refuses keeps its build until the next link.
func (h *holding) offerUpdate(ctx context.Context, p Peer) {
	if h.c.cfg.Releases == nil {
		return
	}
	u, note, ok := h.c.cfg.Releases.Update(ctx, p)
	up := domain.MachineUpdate{Reason: note}
	if note != "" {
		up.State = domain.UpdateRefused
	}
	if ok {
		h.noteUpdate(ctx, p, domain.MachineUpdate{State: domain.UpdateUpdating, Build: u.Build, Since: h.c.cfg.Clock.Now()})
		err := call(ctx, h.link, wire.KindUpdate, u, nil)
		if err == nil || ctx.Err() != nil {
			return
		}
		up = domain.MachineUpdate{State: domain.UpdateRefused, Build: u.Build, Reason: reasonOf(err)}
	}
	h.noteUpdate(ctx, p, up)
}

func (h *holding) noteUpdate(ctx context.Context, p Peer, u domain.MachineUpdate) {
	if err := h.c.cfg.Store.NoteUpdate(context.WithoutCancel(ctx), p.ID, u); err != nil {
		h.log.Warn("update state not recorded", "err", err)
	}
	if u.State != "" {
		h.log.Info("update", "build", p.Build, "to", u.Build, "state", u.State, "reason", u.Reason)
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
