package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

// roomDoc is a machine's room as its row keeps it. Each field has a name of its own, so a build that adds one still
// reads a row an older build wrote, and an older build reads past the one it does not know.
type roomDoc struct {
	Slots    int             `json:"slots"`
	Free     int             `json:"free"`
	Taken    int             `json:"taken"`
	Holders  []domain.TaskID `json:"holders"`
	Boxes    []boxDoc        `json:"boxes,omitempty"`
	Wake     *wakeDoc        `json:"wake"`
	Updating bool            `json:"updating"`
	Draining bool            `json:"draining"`
	Proto    int             `json:"proto"`
	Typed    bool            `json:"typed"`
	ByBox    bool            `json:"by_box,omitempty"`
	Asks     []wakeDoc       `json:"asks,omitempty"`
}

type boxDoc struct {
	Key   domain.TaskID  `json:"key"`
	Name  domain.BoxName `json:"name"`
	Owner domain.Person  `json:"owner"`
}

type wakeDoc struct {
	ID    domain.TaskID `json:"id"`
	Slots int           `json:"slots"`
}

func docOf(r domain.Room) roomDoc {
	d := roomDoc{Slots: r.Slots, Free: r.Free, Taken: r.Taken, Holders: r.Holders, Updating: r.Updating, Draining: r.Draining, Proto: r.Proto, Typed: r.Typed, ByBox: r.ByBox}
	if r.Wake != nil {
		d.Wake = &wakeDoc{ID: r.Wake.ID, Slots: r.Wake.Slots}
	}
	for _, b := range r.Boxes {
		d.Boxes = append(d.Boxes, boxDoc(b))
	}
	for _, a := range r.Asks {
		d.Asks = append(d.Asks, wakeDoc(a))
	}
	return d
}

func (d roomDoc) room() domain.Room {
	r := domain.Room{Slots: d.Slots, Free: d.Free, Taken: d.Taken, Holders: d.Holders, Updating: d.Updating, Draining: d.Draining, Proto: d.Proto, Typed: d.Typed, ByBox: d.ByBox}
	if d.Wake != nil {
		r.Wake = &domain.QueuedTask{ID: d.Wake.ID, Slots: d.Wake.Slots}
	}
	for _, b := range d.Boxes {
		r.Boxes = append(r.Boxes, domain.BoxHolder(b))
	}
	for _, a := range d.Asks {
		r.Asks = append(r.Asks, domain.QueuedTask(a))
	}
	return r
}

// roomOf reads a stored room. A row with none, or one this build cannot read, has no room, which a page words as plain
// Queued rather than fail the machine list.
func roomOf(raw []byte) *domain.Room {
	if raw == nil {
		return nil
	}
	var d roomDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil
	}
	r := d.room()
	return &r
}

// NoteRoom stores what the machine can take now, or clears it for nil, and says whether link gen still holds the
// machine. A link that lost it, by a newer link, a disconnect or a revoke, writes nothing.
func (s *Store) NoteRoom(ctx context.Context, id domain.RunnerID, gen int64, room *domain.Room) (bool, error) {
	var doc any
	if room != nil {
		b, err := json.Marshal(docOf(*room))
		if err != nil {
			return false, fmt.Errorf("note host room: %w", err)
		}
		doc = b
	}
	n, err := s.exec(ctx, "note host room", "UPDATE machines SET room = $3 WHERE id = $1 AND link_gen = $2 AND revoked_at IS NULL", string(id), gen, doc)
	return n == 1, err
}
