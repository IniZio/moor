package web

import (
	"net/http"
	"strings"
)

func (s *server) pageData(r *http.Request) page {
	return page{Person: personOf(r.Context()), Org: s.cfg.OrgName}
}

func (s *server) settingsPage(w http.ResponseWriter, r *http.Request) {
	cur, err := s.deps.Settings.Current(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, settingsPage(s.pageData(r), cur))
}

// notFound answers a path the portal does not have. A browser asking for a page gets one in the portal's layout,
// and Clear-Site-Data drops the copy it kept of whatever sent it here. Every other request keeps the bare answer.
func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") || apiPath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Clear-Site-Data", `"cache"`)
	p := page{Person: strings.TrimSpace(r.Header.Get(s.cfg.UserHeader)), Org: s.cfg.OrgName}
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
	writeJSON(w, http.StatusOK, map[string]string{"name": personOf(r.Context())})
}
