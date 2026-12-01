package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

type sightKey struct{}

// sightOf is what the request's person sees: their repositories with own sign-in, every one with the header.
func sightOf(ctx context.Context) domain.Sight {
	s, _ := ctx.Value(sightKey{}).(domain.Sight)
	return s
}

type taskKey struct{}

func taskOf(ctx context.Context) domain.Task {
	t, _ := ctx.Value(taskKey{}).(domain.Task)
	return t
}

// taskNeed is what a route does to the task its path names, as the sentence that refuses it, empty when allowed.
type taskNeed func(domain.Sight, domain.Repo) string

var (
	seeTask       taskNeed = func(domain.Sight, domain.Repo) string { return "" }
	changeTask    taskNeed = domain.Sight.Refusal
	startFromTask taskNeed = domain.Sight.StartRefusal
)

// onTask guards each route on one task: an unseen one is not found, a refused change answers 403 and why.
func (s *server) onTask(need taskNeed) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sight := sightOf(r.Context())
			if !sight.Limited() {
				next.ServeHTTP(w, r)
				return
			}
			t, ok := s.seenTask(w, r, sight)
			if !ok {
				return
			}
			if why := need(sight, t.Repo); why != "" {
				refusal(w, r, http.StatusForbidden, why)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), taskKey{}, t)))
		})
	}
}

func (s *server) seenTask(w http.ResponseWriter, r *http.Request, sight domain.Sight) (domain.Task, bool) {
	t, err := s.deps.Tasks.Load(r.Context(), taskID(r))
	switch {
	case errors.Is(err, domain.ErrNotFound) || (err == nil && !sight.Sees(t.Repo)):
		s.notFound(w, r)
	case err != nil:
		serverError(w, r, err)
	default:
		return t, true
	}
	return t, false
}
