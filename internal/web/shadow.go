package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// proxyShadow hands a measured task's call to GitHub, which its proxy sent here, to the task's shadow forge.
func (s *server) proxyShadow(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "task")
	h, err := s.deps.Proxies.Shadow(r.Context(), domain.TaskID(id), bearer(r))
	if err != nil {
		proxyError(w, r, err)
		return
	}
	r.Header.Del("Authorization")
	http.StripPrefix("/internal/shadow/"+id, h).ServeHTTP(w, r)
}

// shadowMade fills each row with what its task made on its shadow forge, and says whether any made something. A
// shadow that cannot be read leaves its row bare.
func (s *server) shadowMade(ctx context.Context, rows []compareRow) bool {
	if s.deps.Proxies == nil {
		return false
	}
	any := false
	for i := range rows {
		made, err := s.deps.Proxies.ShadowMade(ctx, domain.TaskID(rows[i].Task))
		if err != nil {
			log.Printf("shadow of task %s: %v", rows[i].Task, err)
		}
		rows[i].Made = made
		any = any || len(made.Branches)+len(made.Pulls) > 0
	}
	return any
}

type shadowPullView struct {
	Task string
	Pull domain.ShadowPull
	Diff string
}

// shadowPullPage shows a pull request a measured task opened on its shadow forge: its title, branch, body and diff.
func (s *server) shadowPullPage(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	id := taskID(r)
	p, diff, err := s.deps.Proxies.ShadowPull(r.Context(), id, n)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		s.notFound(w, r)
	case err != nil:
		serverError(w, r, err)
	default:
		render(w, r, http.StatusOK, shadowPullPage(s.pageData(r), shadowPullView{Task: string(id), Pull: p, Diff: diff}))
	}
}
