package web

import (
	"net/http"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

func (s *server) pageData(r *http.Request) page {
	return s.topOf(r, page{Person: shownName(r.Context()), Org: s.cfg.OrgName, Build: s.cfg.Build, SignOut: s.deps.SignIn != nil})
}

func (s *server) settingsPage(w http.ResponseWriter, r *http.Request) { s.settingsTab(w, r, "general") }

func (s *server) settingsIndexPage(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, settingsIndex(s.settingsPageData(r)))
}

func (s *server) networkPage(w http.ResponseWriter, r *http.Request) { s.settingsTab(w, r, "network") }

func selectedN(e *domain.SettingsEntry) int {
	if e == nil {
		return 0
	}
	return e.N
}

// notFound answers a path the portal does not have. A browser asking for a page gets one in the portal's layout,
// and Clear-Site-Data drops the copy it kept of whatever sent it here. Every other request keeps the bare answer.
func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") || apiPath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Clear-Site-Data", `"cache"`)
	p := page{Org: s.cfg.OrgName, Build: s.cfg.Build}
	if s.deps.SignIn == nil {
		p.Person = strings.TrimSpace(r.Header.Get(s.cfg.UserHeader))
	}
	render(w, r, http.StatusNotFound, notFoundPage(p))
}

func apiPath(path string) bool {
	for _, prefix := range []string{"/api/", "/hooks/", "/runner/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	if a, ok := accountOf(r.Context()); ok {
		writeJSON(w, http.StatusOK, map[string]string{"name": a.Login, "id": a.ID, "login": a.Login})
		return
	}
	p := personOf(r.Context())
	if svc, ok := p.Service(); ok {
		writeJSON(w, http.StatusOK, map[string]string{"name": svc, "service": svc})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": string(p)})
}
