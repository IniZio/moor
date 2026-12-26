package web

import (
	"errors"
	"net/http"

	"github.com/IniZio/moor/internal/conversation"
)

// input takes a line a person typed to a task. One typed before the task's agent is up is kept as a held line, which
// the task's start carries to the runner; any other is typed through the replica that holds the link.
func (s *server) input(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	t, err := s.deps.Tasks.Load(r.Context(), id)
	if err == nil && s.talk.Holds(t) {
		s.holdLine(w, r)
		return
	}
	s.routed("/input", s.inputHere)(w, r)
}

// holdLine keeps a line typed to a task that has not started.
func (s *server) holdLine(w http.ResponseWriter, r *http.Request) {
	text, ok := typedText(w, r)
	if !ok {
		return
	}
	err := s.talk.Hold(r.Context(), taskID(r), personOf(r.Context()), text)
	switch {
	case refusedSeat(w, r, err):
	case err != nil:
		serverError(w, r, err)
	default:
		sentQuietly(w, r, true)
	}
}

// refusedSeat answers a line refused because another person holds the keyboard, naming them, and tells whether it was.
func refusedSeat(w http.ResponseWriter, r *http.Request, err error) bool {
	var seat conversation.SeatHeld
	if !errors.As(err, &seat) {
		return false
	}
	w.Header().Set(keyboardHeader, string(seat))
	refuse(w, r, http.StatusConflict, seat.Error())
	return true
}
