package web

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// maxShadowBody bounds what a proxy saves of its task's shadow forge: diffs are cut at 1 MiB each.
const maxShadowBody = 16 << 20

// proxySaveShadow keeps what a measured task made on the shadow forge its proxy serves.
func (s *server) proxySaveShadow(w http.ResponseWriter, r *http.Request) {
	var in wire.ShadowMade
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxShadowBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "the body is not what this route takes", http.StatusBadRequest)
		return
	}
	if err := s.deps.Proxies.SaveShadow(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), shadowOf(in)); err != nil {
		proxyError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func shadowOf(in wire.ShadowMade) domain.ShadowMade {
	var m domain.ShadowMade
	for _, b := range in.Branches {
		m.Branches = append(m.Branches, domain.ShadowBranch{Name: b.Name, Subjects: b.Subjects})
	}
	notes := func(list []wire.ShadowNote) []domain.ShadowNote {
		var out []domain.ShadowNote
		for _, n := range list {
			out = append(out, domain.ShadowNote{Body: n.Body, State: n.State})
		}
		return out
	}
	for _, p := range in.Pulls {
		m.Pulls = append(m.Pulls, domain.ShadowPull{
			Number: p.Number, Title: p.Title, Head: p.Head, Base: p.Base, Body: p.Body, Diff: p.Diff,
			Comments: notes(p.Comments), Reviews: notes(p.Reviews),
		})
	}
	return m
}

// shadowMade fills each row with what its task made on its shadow forge, and says whether any made something. A
// row whose saved state cannot be read stays bare.
func (s *server) shadowMade(ctx context.Context, rows []compareRow) bool {
	if s.deps.Proxies == nil {
		return false
	}
	made := false
	for i := range rows {
		m, err := s.deps.Proxies.ShadowMade(ctx, domain.TaskID(rows[i].Task))
		if err != nil {
			log.Printf("shadow of task %s: %v", rows[i].Task, err)
		}
		rows[i].Made = m
		made = made || !m.Empty()
	}
	return made
}

type shadowPullView struct {
	Task string
	Pull domain.ShadowPull
}

// shadowPullPage shows a pull request a measured task opened on its shadow forge: its title, branch, body, diff,
// comments and reviews.
func (s *server) shadowPullPage(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil || s.deps.Proxies == nil {
		s.notFound(w, r)
		return
	}
	id := taskID(r)
	m, err := s.deps.Proxies.ShadowMade(r.Context(), id)
	if err != nil {
		serverError(w, r, err)
		return
	}
	p, ok := m.Pull(n)
	if !ok {
		s.notFound(w, r)
		return
	}
	render(w, r, http.StatusOK, shadowPullPage(s.pageData(r), shadowPullView{Task: string(id), Pull: p}))
}
