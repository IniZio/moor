package machine

import (
	"context"
	"errors"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// updateRetry is how long after a refusal a tick offers the update again. A runner refuses while a boot runs, and
// would otherwise keep its old build until it next links.
const updateRetry = time.Minute

// offerUpdate names the portal's build and records on the row where it stands, and says whether the runner took it. The
// row says updating before the offer goes out. The runner swaps at once and its restart cuts the boots in flight; its
// next link clears the row, and the portal asks again there for the Box starts the restart cut. One that refuses is
// offered it again a minute on.
func (h *holding) offerUpdate(ctx context.Context, p Peer) bool {
	if h.c.cfg.Releases == nil {
		return false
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
			return err == nil
		}
		up = domain.MachineUpdate{State: domain.UpdateRefused, Build: u.Build, Reason: reasonOf(err)}
	}
	h.noteUpdate(ctx, p, up)
	if up.State == domain.UpdateRefused {
		h.mu.Lock()
		h.updateDue = h.c.cfg.Clock.Now().Add(updateRetry)
		h.mu.Unlock()
	}
	return false
}

// retryUpdate offers a refused update again once it is due, one offer at a time.
func (h *holding) retryUpdate(ctx context.Context) {
	h.mu.Lock()
	due := !h.updateDue.IsZero() && !h.c.cfg.Clock.Now().Before(h.updateDue)
	if due {
		h.updateDue = time.Time{}
	}
	h.mu.Unlock()
	if due {
		h.wg.Go(func() { h.offerUpdate(ctx, h.peer) })
	}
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
// and is told the rest on its next link, then the Box starts a cut left starting, then the images to fetch.
func (h *holding) offerOnLink(ctx context.Context, p Peer) {
	if !h.offerUpdate(ctx, p) {
		h.askCutStarts(ctx)
	}
	h.offerImages(ctx)
}

// noteLayout records the layout the runner's protocol gives, whatever the image offer does, and has the warm service
// sweep on a change, so the machine's warm builds are queued for the trees it lays out.
func (h *holding) noteLayout(ctx context.Context) {
	changed, err := h.c.cfg.Store.NoteLayout(context.WithoutCancel(ctx), h.id, domain.MachineLayoutOf(h.layoutFor()))
	if err != nil {
		h.log.Warn("layout not recorded", "err", err)
	}
	if changed && h.c.cfg.Warm != nil {
		h.c.cfg.Warm.Soon()
	}
}

// noteSlots records the slots the runner said it has. A failed write is logged and the link goes on.
func (h *holding) noteSlots(ctx context.Context) {
	if err := h.c.cfg.Store.NoteSlots(context.WithoutCancel(ctx), h.id, h.slots); err != nil {
		h.log.Warn("slots not recorded", "err", err)
	}
}

// offerImages names the operator's task images, so a runner that is new or just updated fetches the ones it lacks before
// a task start needs them. A runner that does not know the op is left as it is. Its answer, the Box image's content,
// is recorded, and a change sweeps the warm keys.
func (h *holding) offerImages(ctx context.Context) {
	im := h.c.cfg.Images
	if im == (wire.Images{}) {
		return
	}
	keep, err := h.locked(ctx)
	if err != nil {
		h.log.Warn("images not offered: the locked images could not be read", "err", err)
		return
	}
	offer := wire.ImagesOffer{Images: im, Keep: keep}
	var reply wire.ImagesReply
	if err := call(ctx, h.link, wire.KindImages, offer, &reply); err != nil {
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

// locked are the images live tasks' locks name, none when the portal keeps no locks.
func (h *holding) locked(ctx context.Context) ([]string, error) {
	if h.c.cfg.Locked == nil {
		return nil, nil
	}
	return h.c.cfg.Locked(ctx)
}

func reasonOf(err error) string {
	var we *wire.Error
	if errors.As(err, &we) {
		return we.Msg
	}
	return err.Error()
}
