package web

import (
	"errors"
	"net/http"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// input takes a line a person typed to a task by its road, the one a line from Slack or GitHub takes. One typed before
// the task's agent is up is kept as a held line, which the task's start carries to the runner. One to an ended task
// whose containers are gone starts it again, held for that start the same way. Any other is typed through the replica
// that holds the link, which answers why when the task takes none.
func (s *server) input(w http.ResponseWriter, r *http.Request) {
	road := domain.LineTyped
	if t, err := s.deps.Tasks.Load(r.Context(), taskID(r)); err == nil {
		road = s.talk.Road(r.Context(), t)
	}
	switch road {
	case domain.LineHeld:
		s.holdLine(w, r)
	case domain.LineReopens:
		s.reopenLine(w, r)
	case domain.LineTyped, domain.LineRefused:
		s.routed("/input", s.inputHere)(w, r)
	}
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

// reopenLine starts an ended task whose containers are gone again with the line held for its start. The message box gets
// a toast that says so.
func (s *server) reopenLine(w http.ResponseWriter, r *http.Request) {
	text, ok := typedText(w, r)
	if !ok {
		return
	}
	out, reopened, err := s.talk.Reopen(r.Context(), taskID(r), personOf(r.Context()), text)
	if refusedSeat(w, r, err) {
		return
	}
	if msg, gone := s.keyGoneText(r.Context(), err); gone {
		refuse(w, r, http.StatusConflict, msg)
		return
	}
	switch {
	case err != nil:
		serverError(w, r, err)
	case !reopened:
		refuse(w, r, http.StatusConflict, conversation.NoLongerTyped)
	case isHTMX(r):
		w.Header().Set("HX-Reswap", "none")
		render(w, r, http.StatusOK, toastResponse(toastOK, reopenedText(out.Task.ID, out.Task.Harness)))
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
