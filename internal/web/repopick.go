package web

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

func (s *server) pickRoutes(r chi.Router) {
	r.Get("/api/repositories/pick", s.pickRepo)
	r.Get("/api/repositories/pick/list", s.pickList)
}

// pickedMenu is the menu with the repository the request names picked, so the pick lives in the page's hidden field
// and the server keeps none.
func (s *server) pickedMenu(r *http.Request) repoMenu {
	m := s.repoMenuOf(r.Context())
	m = s.forSavedTask(r.Context(), m, r.URL.Query().Get("spec"))
	if repo, err := domain.ParseRepo(r.URL.Query().Get("repository")); err == nil {
		m = m.with(repo)
	}
	m.Hero = r.URL.Query().Get("hero") != ""
	if m.Hero {
		m.Boxes = s.ownBoxes(r.Context())
		m = m.inBox(r.URL.Query().Get("box"))
	}
	return m
}

// forSavedTask narrows m to the repositories the Run of the saved task name offers, and leaves it as it is for no name.
func (s *server) forSavedTask(ctx context.Context, m repoMenu, name string) repoMenu {
	if name == "" || s.deps.Specs == nil {
		return m
	}
	files, err := s.deps.Specs.TaskSpecs(ctx)
	if err != nil {
		return m
	}
	for _, f := range files {
		if f.Valid() && string(f.Spec.Name) == name {
			return m.forRun(specEntry{Name: name, Spec: f.Spec})
		}
	}
	return m
}

// pickRepo answers a row: the picker on the repository named, and the foot to match.
func (s *server) pickRepo(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, pickResponse(s.pickedMenu(r)))
}

// pickList answers the search box with the rows that match what was typed, and the lines under them.
func (s *server) pickList(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, pickFound(s.pickedMenu(r), r.URL.Query().Get("q")))
}
