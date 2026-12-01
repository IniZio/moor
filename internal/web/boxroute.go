package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Boxes starts, stops and lists a task's Boxes for its desk. VerifyTask tells whether token is the task's own
// task-scope token. EnsureBox blocks until the start ends; it and StopBox run only on the replica that holds the
// task's link. BoxesOf reads the rows, so any replica answers it.
type Boxes interface {
	VerifyTask(id domain.TaskID, token string) bool
	EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (wire.BoxAnswer, error)
	StopBox(ctx context.Context, id domain.TaskID, name domain.BoxName) error
	BoxesOf(ctx context.Context, id domain.TaskID) ([]domain.NamedBox, error)
}

type listedBox struct {
	Name   string          `json:"name"`
	State  domain.BoxState `json:"state"`
	Detail string          `json:"detail,omitempty"`
}

// boxRoutes serve the desk's Boxes with its task's token and no person, and the hops of them between replicas. The
// route of one unnamed Box is main's, as the desk asked before Boxes had names.
func (s *server) boxRoutes(r chi.Router) {
	if s.deps.Boxes == nil {
		return
	}
	r.Post("/internal/tasks/{id}/box", s.deskBox(s.startHere))
	r.Post("/internal/tasks/{id}/boxes/{name}", s.deskBox(s.startHere))
	r.Get("/internal/tasks/{id}/boxes/{name}", s.deskBox(s.execHere))
	r.Delete("/internal/tasks/{id}/boxes/{name}", s.deskBox(s.stopHere))
	r.Get("/internal/tasks/{id}/boxes", s.listBoxes)
	r.With(s.replica).Post("/internal/box/{id}", s.local(s.startHere))
	r.With(s.replica).Post("/internal/box/{id}/{name}", s.local(s.startHere))
	r.With(s.replica).Get("/internal/box/{id}/{name}", s.local(s.execHere))
	r.With(s.replica).Delete("/internal/box/{id}/{name}", s.local(s.stopHere))
}

func (s *server) deskBox(here func(http.ResponseWriter, *http.Request, domain.TaskID)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := taskID(r)
		if !s.deps.Boxes.VerifyTask(id, bearer(r)) {
			http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
			return
		}
		name, ok := boxName(w, r)
		if !ok {
			return
		}
		holder, isHere, err := s.deps.Terms.TermHolder(r.Context(), id)
		switch {
		case err != nil:
			s.boxError(w, r, id, err)
		case isHere:
			here(w, r, id)
		default:
			if err := s.hop(w, r, holder, "/internal/box/"+string(id)+"/"+string(name)); err != nil {
				s.boxError(w, r, id, err)
			}
		}
	}
}

// boxName reads the Box a route names, main when it names none, and answers a bad name itself.
func boxName(w http.ResponseWriter, r *http.Request) (domain.BoxName, bool) {
	name, err := domain.ParseBoxName(chi.URLParam(r, "name"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return "", false
	}
	return name, true
}

// startHere waits for the start as long as it takes: the desk's command bounds the wait, not the server's timeouts.
func (s *server) startHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	name, ok := boxName(w, r)
	if !ok {
		return
	}
	fresh, _ := strconv.ParseBool(r.URL.Query().Get("fresh"))
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	var in struct{ Reason string }
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
	out, err := s.deps.Boxes.EnsureBox(r.Context(), id, name, fresh, startReason(in.Reason))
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

// execHere is box exec's ask: a Box the task made is started when stopped, and a name it never made starts nothing.
func (s *server) execHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	name, ok := boxName(w, r)
	if !ok {
		return
	}
	boxes, err := s.deps.Boxes.BoxesOf(r.Context(), id)
	if err != nil {
		s.boxError(w, r, id, err)
		return
	}
	if name != domain.MainBox && !slices.ContainsFunc(boxes, func(b domain.NamedBox) bool { return b.Name == name }) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this task has no Box " + string(name)})
		return
	}
	r.URL.RawQuery = ""
	s.startHere(w, r, id)
}

func (s *server) stopHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	name, ok := boxName(w, r)
	if !ok {
		return
	}
	if err := s.deps.Boxes.StopBox(r.Context(), id, name); err != nil {
		s.boxError(w, r, id, err)
		return
	}
	writeJSON(w, http.StatusOK, listedBox{Name: string(name), State: domain.BoxStopped})
}

func (s *server) listBoxes(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	if !s.deps.Boxes.VerifyTask(id, bearer(r)) {
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
		return
	}
	boxes, err := s.deps.Boxes.BoxesOf(r.Context(), id)
	if err != nil {
		s.boxError(w, r, id, err)
		return
	}
	out := make([]listedBox, len(boxes))
	for i, b := range boxes {
		out[i] = listedBox{Name: string(b.Name), State: b.State, Detail: b.Detail}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string][]listedBox{"boxes": out})
}

// boxError answers a Box ask that did not come to an outcome. A name the task has no Box by is the asker's to fix. One
// cut short, whose start may carry on, is worth asking again, which 503 says; a task with no session is not.
func (s *server) boxError(w http.ResponseWriter, r *http.Request, id domain.TaskID, err error) {
	switch {
	case errors.Is(err, domain.ErrBadBoxName):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, domain.ErrNoSession) || errors.Is(err, domain.ErrNotFound):
		s.termError(w, r, id, err)
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "The Box did not answer: " + err.Error() + ". Run the command again."})
	}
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
