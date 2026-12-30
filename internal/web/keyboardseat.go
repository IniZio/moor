package web

import (
	"context"
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

type seatAnswer struct {
	Person domain.Person `json:"person"`
	Name   string        `json:"name"`
}

// seatOf is who holds task id's keyboard and the name they show by. The seat lives where the terminal's connections
// meet, on the replica that holds the link, so another replica asks that one. A portal with no terminals has only its own.
// Only a page draw asks; the stream's per-second check reads the local seat, so there the box follows at the next draw.
func (s *server) seatOf(ctx context.Context, id domain.TaskID) (domain.Person, string) {
	if s.deps.Terms != nil {
		if holder, here, err := s.deps.Terms.TermHolder(ctx, id); err == nil && !here {
			return peers{secret: s.cfg.InternalSecret}.SeatAt(ctx, holder, id, personOf(ctx))
		}
	}
	return s.deps.Keyboard.Holder(id)
}

func (s *server) seatHere(w http.ResponseWriter, _ *http.Request, id domain.TaskID) {
	person, name := s.deps.Keyboard.Holder(id)
	writeJSON(w, http.StatusOK, seatAnswer{Person: person, Name: name})
}
