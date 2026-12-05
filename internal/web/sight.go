package web

import (
	"context"
	"errors"
	"fmt"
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

// loadSeen loads a task the sight sees. A task it does not see is domain.ErrNotFound, as one that does not exist is.
func (s *server) loadSeen(ctx context.Context, sight domain.Sight, id domain.TaskID) (domain.Task, error) {
	t, err := s.deps.Tasks.Load(ctx, id)
	if err == nil && !sight.Sees(t.Repo) {
		return domain.Task{}, fmt.Errorf("task %s: %w", id, domain.ErrNotFound)
	}
	return t, err //nolint:wrapcheck // the store names the task
}

func (s *server) seenTask(w http.ResponseWriter, r *http.Request, sight domain.Sight) (domain.Task, bool) {
	t, err := s.loadSeen(r.Context(), sight, taskID(r))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		s.notFound(w, r)
	case err != nil:
		serverError(w, r, err)
	default:
		return t, true
	}
	return t, false
}
