package machine

import (
	"context"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// roomKept is what this link last did to its machine's stored room. known is false until a store call of this link
// worked, so a link never trusts what an older link left on the row; room is nil once cleared.
type roomKept struct {
	known bool
	room  *domain.Room
}

func (h *holding) storeRoom(ctx context.Context, room domain.Room) {
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	if room.ByBox {
		given := h.room.given - h.room.seen
		room.Free, room.Taken, room.Asks = max(room.Free-given, 0), room.Taken+given, h.askList()
	}
	if k := h.kept; k.known && k.room != nil && k.room.Same(room) {
		return
	}
	room.Holders = slices.Clone(room.Holders)
	h.noteRoom(ctx, &room)
}

// clearRoom clears the stored room, as a pass that failed knows nothing a page should word.
func (h *holding) clearRoom(ctx context.Context) {
	h.room.mu.Lock()
	defer h.room.mu.Unlock()
	if h.kept.known && h.kept.room == nil {
		return
	}
	h.noteRoom(ctx, nil)
}

// noteRoom runs after the link may have ended, so it is not cut short with it: the row's generation check keeps a
// newer link's room.
func (h *holding) noteRoom(ctx context.Context, room *domain.Room) {
	ok, err := h.c.cfg.Store.NoteRoom(context.WithoutCancel(ctx), h.id, h.gen, room)
	if err != nil {
		h.log.Warn("room not stored", "err", err)
	}
	h.kept = roomKept{}
	if err == nil && ok {
		h.kept = roomKept{known: true, room: room}
	}
}
