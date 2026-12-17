package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// taskFiles is the address under which the files of every version of a task are served.
func taskFiles(id domain.TaskID) string {
	return "/files/" + url.PathEscape(string(id)) + "/"
}

// signedFile is the address that lets anyone read the file at p of version n of the task, for a while.
func (s *server) signedFile(id domain.TaskID, n int, p string) string {
	return taskFiles(id) + strconv.Itoa(n) + "/" + escapePath(p) + "?" + s.deps.Results.Sign(id, n, p)
}

// signedResultFile reads the file a signed address names, or answers why it serves none and gives false.
func (s *server) signedResultFile(w http.ResponseWriter, r *http.Request) (domain.TaskID, int, domain.ResultManifest, domain.ResultFile, bool) {
	n, ok := version(w, r)
	if !ok {
		return "", 0, domain.ResultManifest{}, domain.ResultFile{}, false
	}
	id := domain.TaskID(chi.URLParam(r, "id"))
	// The router hands the path on decoded, or as sent when the request spells it its own way, so read it as sent.
	parts := strings.SplitN(r.URL.EscapedPath(), "/", 5)
	name, err := url.PathUnescape(parts[len(parts)-1])
	q := r.URL.Query()
	switch {
	case err != nil || len(parts) < 5 || name == "":
		http.NotFound(w, r)
		return "", 0, domain.ResultManifest{}, domain.ResultFile{}, false
	case !s.deps.Results.Signed(id, n, name, q.Get("exp"), q.Get("sig")):
		pageError(w, r, domain.ErrBadToken)
		return "", 0, domain.ResultManifest{}, domain.ResultFile{}, false
	}
	page, err := s.deps.Results.Page(r.Context(), id, n)
	if !pageError(w, r, err) {
		return "", 0, domain.ResultManifest{}, domain.ResultFile{}, false
	}
	var f domain.ResultFile
	if page.Manifest != nil {
		f, ok = page.Manifest.File(name)
	}
	if page.Manifest == nil || !ok {
		http.NotFound(w, r)
		return "", 0, domain.ResultManifest{}, domain.ResultFile{}, false
	}
	return id, n, *page.Manifest, f, true
}
