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

// maxShadowBody bounds what a proxy saves of its task's shadow forge: its bundle of at most 50 MiB, base64 in JSON,
// and diffs cut at 1 MiB each.
const maxShadowBody = 96 << 20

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

// proxyShadow gives a measured task's proxy what it last saved of its shadow forge.
func (s *server) proxyShadow(w http.ResponseWriter, r *http.Request) {
	sv, err := s.deps.Proxies.ShadowSaved(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r))
	if err != nil {
		proxyError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, shadowWire(sv))
}

func shadowOf(in wire.ShadowMade) domain.ShadowSaved {
	sv := domain.ShadowSaved{Bundle: in.Bundle}
	for _, b := range in.Branches {
		sv.Made.Branches = append(sv.Made.Branches, domain.ShadowBranch{Name: b.Name, SHA: b.SHA, Subjects: b.Subjects})
	}
	notes := func(list []wire.ShadowNote) []domain.ShadowNote {
		var out []domain.ShadowNote
		for _, n := range list {
			out = append(out, domain.ShadowNote{ID: n.ID, Body: n.Body, State: n.State, At: n.At})
		}
		return out
	}
	for _, p := range in.Pulls {
		sv.Made.Pulls = append(sv.Made.Pulls, domain.ShadowPull{
			Number: p.Number, Title: p.Title, Head: p.Head, Base: p.Base, Body: p.Body, Diff: p.Diff, SHA: p.SHA, Created: p.Created,
			Comments: notes(p.Comments), Reviews: notes(p.Reviews),
		})
	}
	return sv
}

func shadowWire(sv domain.ShadowSaved) wire.ShadowMade {
	out := wire.ShadowMade{Branches: []wire.ShadowBranch{}, Pulls: []wire.ShadowPull{}, Bundle: sv.Bundle}
	for _, b := range sv.Made.Branches {
		out.Branches = append(out.Branches, wire.ShadowBranch{Name: b.Name, SHA: b.SHA, Subjects: b.Subjects})
	}
	notes := func(list []domain.ShadowNote) []wire.ShadowNote {
		var w []wire.ShadowNote
		for _, n := range list {
			w = append(w, wire.ShadowNote{ID: n.ID, Body: n.Body, State: n.State, At: n.At})
		}
		return w
	}
	for _, p := range sv.Made.Pulls {
		out.Pulls = append(out.Pulls, wire.ShadowPull{
			Number: p.Number, Title: p.Title, Head: p.Head, Base: p.Base, Body: p.Body, Diff: p.Diff, SHA: p.SHA, Created: p.Created,
			Comments: notes(p.Comments), Reviews: notes(p.Reviews),
		})
	}
	return out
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
	// Repo names the repository the pull request is in, under the title, at the address that carries one; the address without leaves it unnamed.
	Repo string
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
	s.showShadowPull(w, r, shadowPullView{Task: string(id)}, m, n)
}

// shadowRepoPullPage shows a pull request a Try's arm opened in its copy of any repository: the task's own, or another
// on the task's host. {id} is any task of the arm, and the reader must see the repository, which a reader who does not
// gets the 404 of a page that is not there.
func (s *server) shadowRepoPullPage(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil || s.deps.Proxies == nil {
		s.notFound(w, r)
		return
	}
	sight := sightOf(r.Context())
	t, ok := s.seenTask(w, r, sight)
	if !ok {
		return
	}
	repo, err := domain.ParseRepo(string(t.Repo.Host) + "/" + chi.URLParam(r, "owner") + "/" + chi.URLParam(r, "name"))
	if err != nil || t.ArmRun == "" || !sight.Sees(repo) {
		s.notFound(w, r)
		return
	}
	m, err := s.deps.Proxies.CopyMade(r.Context(), t.ArmRun, repo)
	if err != nil {
		serverError(w, r, err)
		return
	}
	s.showShadowPull(w, r, shadowPullView{Task: string(t.ID), Repo: string(repo.Path)}, m, n)
}

// showShadowPull draws pull request n of m as v names it, or the 404 when m has none of that number.
func (s *server) showShadowPull(w http.ResponseWriter, r *http.Request, v shadowPullView, m domain.ShadowMade, n int) {
	p, ok := m.Pull(n)
	if !ok {
		s.notFound(w, r)
		return
	}
	v.Pull = p
	render(w, r, http.StatusOK, shadowPullPage(s.pageData(r), v))
}
