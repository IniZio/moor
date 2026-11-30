package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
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
	entries, open := s.historyAt(r)
	render(w, r, http.StatusOK, settingsPage(s.pageData(r), cur, entries, open))
}

// historyAt reads the version a link asks History to open with, as ?version=N. A version that is not there, or a
// history that cannot be read, leaves History closed, since the editor is what the person came for.
func (s *server) historyAt(r *http.Request) ([]domain.SettingsEntry, *domain.SettingsEntry) {
	n, err := strconv.Atoi(r.URL.Query().Get("version"))
	if err != nil {
		return nil, nil
	}
	entries, err := s.deps.Settings.History(r.Context())
	if err != nil {
		return nil, nil
	}
	for i := range entries {
		if entries[i].N == n {
			return entries, &entries[i]
		}
	}
	return nil, nil
}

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
