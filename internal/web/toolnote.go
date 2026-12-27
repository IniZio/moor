package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// ToolNotes keeps the note a task gets when the tool server its repository declares did not start. ToolNotStarted
// fails with domain.ErrBadToken for a token that is not the task's own task-scope token.
type ToolNotes interface {
	ToolNotStarted(ctx context.Context, id domain.TaskID, token, name, why string) error
}

// toolNoteRoutes serves the route the desk's harness launcher tells a failed tool start on, with its task's token.
func (s *server) toolNoteRoutes(r chi.Router) {
	if s.deps.ToolNotes == nil {
		return
	}
	r.Post("/internal/tasks/{id}/tool-not-started", s.toolNotStarted)
}

func (s *server) toolNotStarted(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Error string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		http.Error(w, "the body is {\"name\": ..., \"error\": ...}", http.StatusBadRequest)
		return
	}
	err := s.deps.ToolNotes.ToolNotStarted(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), in.Name, in.Error)
	switch {
	case errors.Is(err, domain.ErrBadToken):
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "no such task", http.StatusNotFound)
	case errors.Is(err, domain.ErrBadSettings):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
