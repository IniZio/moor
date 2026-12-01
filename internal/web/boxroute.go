package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Boxes starts a task's Box for its desk. VerifyTask tells whether token is the task's own task-scope token.
// EnsureBox blocks until the start ends, and runs only on the replica that holds the task's link.
type Boxes interface {
	VerifyTask(id domain.TaskID, token string) bool
	EnsureBox(ctx context.Context, id domain.TaskID, reason string) (wire.BoxAnswer, error)
}

// boxRoutes serve the desk's Box start with its task's token and no person, and the hop of it between replicas.
func (s *server) boxRoutes(r chi.Router) {
	if s.deps.Boxes == nil {
		return
	}
	r.Post("/internal/tasks/{id}/box", s.deskBox)
	r.With(s.replica).Post("/internal/box/{id}", s.local(s.boxHere))
}

func (s *server) deskBox(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	if !s.deps.Boxes.VerifyTask(id, bearer(r)) {
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
		return
	}
	holder, here, err := s.deps.Terms.TermHolder(r.Context(), id)
	switch {
	case err != nil:
		s.boxError(w, r, id, err)
	case here:
		s.boxHere(w, r, id)
	default:
		if err := s.hop(w, r, holder, "/internal/box/"+string(id)); err != nil {
			s.boxError(w, r, id, err)
		}
	}
}

// boxHere waits for the start as long as it takes: the desk's command bounds the wait, not the server's timeouts.
func (s *server) boxHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	var in struct{ Reason string }
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
	out, err := s.deps.Boxes.EnsureBox(r.Context(), id, startReason(in.Reason))
	if err != nil {
		s.boxError(w, r, id, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// startReason is the command the desk says started the Box, on one line of at most 120 characters.
func startReason(s string) string {
	r := []rune(strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, s)), " "))
	return string(r[:min(len(r), 120)])
}

// boxError answers a start that did not come to an outcome. One cut short, whose start may carry on, is worth asking
// again, which 503 says; a task with no session is not.
func (s *server) boxError(w http.ResponseWriter, r *http.Request, id domain.TaskID, err error) {
	if errors.Is(err, domain.ErrNoSession) || errors.Is(err, domain.ErrNotFound) {
		s.termError(w, r, id, err)
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "The Box start did not finish: " + err.Error() + ". Run the command again."})
}

// replica admits a hop that carries the secret the portal replicas share and names no person.
func (s *server) replica(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.cfg.InternalSecret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.InternalSecret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "not a portal replica", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
