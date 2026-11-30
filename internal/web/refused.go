package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Refusals gives a task's desk the requests its proxies refused. Refused fails with domain.ErrBadToken for a token that
// is not the task's own task-scope token, so a desk reads no other task's list.
type Refusals interface {
	Refused(ctx context.Context, id domain.TaskID, token string) ([]domain.BlockedRequest, error)
}

// refusedRoutes serves the route the desk's refused tool reads, with its task's token and no person.
func (s *server) refusedRoutes(r chi.Router) {
	if s.deps.Refusals == nil {
		return
	}
	r.Get("/internal/tasks/{id}/refused", s.taskRefused)
}

func (s *server) taskRefused(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Refusals.Refused(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r))
	switch {
	case errors.Is(err, domain.ErrBadToken):
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
	case err != nil:
		serverError(w, r, err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, refusedOf(list))
	}
}

// refusedOf is the list as the tool reads it, each row with the reason in the words the Run page uses.
func refusedOf(list []domain.BlockedRequest) wire.RefusedList {
	out := wire.RefusedList{Refused: make([]wire.RefusedRequest, len(list))}
	for i, b := range list {
		out.Refused[i] = wire.RefusedRequest{Host: b.Host, Port: b.Port, Method: string(b.Method), Path: b.Path, Reason: b.ReasonText(), Count: b.Count, LastAt: b.LastAt}
	}
	return out
}
