package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// Skills gives a task's desk the skills of the organisation's home. Skills fails with domain.ErrBadToken for a token that is
// not the task's own task-scope token.
type Skills interface {
	// Skills is a gzip tar of the skills, each file under its skill's folder, and empty when the home has no skills.
	Skills(ctx context.Context, id domain.TaskID, token string) ([]byte, error)
}

// skillRoutes serves the routes the desk calls as its session starts, with its task's token and no person: the one it
// fetches its task's skills from, and the one its launcher tells a declared tool that did not start on.
func (s *server) skillRoutes(r chi.Router) {
	s.toolNoteRoutes(r)
	if s.deps.Skills == nil {
		return
	}
	r.Get("/internal/tasks/{id}/skills", s.taskSkills)
}

func (s *server) taskSkills(w http.ResponseWriter, r *http.Request) {
	archive, err := s.deps.Skills.Skills(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r))
	switch {
	case errors.Is(err, domain.ErrBadToken):
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "no such task", http.StatusNotFound)
	case err != nil:
		serverError(w, r, err)
	case len(archive) == 0:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(archive)
	}
}
