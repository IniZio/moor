package web

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// redeliverAsk is a person sending an answer again whose typing failed.
func (s *server) redeliverAsk(w http.ResponseWriter, r *http.Request) {
	ask, err := strconv.ParseInt(chi.URLParam(r, "ask"), 10, 64)
	if err != nil {
		http.Error(w, "no such ask", http.StatusNotFound)
		return
	}
	list, err := s.deps.Asks.List(r.Context(), taskID(r))
	if err != nil {
		serverError(w, r, err)
		return
	}
	i := slices.IndexFunc(list, func(a domain.Ask) bool { return a.ID == ask })
	switch {
	case i < 0:
		http.Error(w, "no such ask", http.StatusNotFound)
	case !list[i].Answered || (list[i].Delivery != domain.AnswerUndelivered && list[i].Delivery != domain.AnswerDue):
		http.Error(w, "only an answer that did not reach the agent is sent again", http.StatusConflict)
	default:
		got, err := s.talk.Deliver(r.Context(), list[i], personOf(r.Context()))
		s.writeAsk(w, r, got, err)
	}
}
