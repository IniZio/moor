package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// copyRepo is the repository the path of a copy route names.
func copyRepo(r *http.Request) domain.Repo {
	return domain.Repo{
		Host: domain.RepoHost(chi.URLParam(r, "host")),
		Path: domain.RepoPath(chi.URLParam(r, "owner") + "/" + chi.URLParam(r, "name")),
	}
}

// proxyCopy gives a measured task's proxy the copy its arm holds of a repository, when it is newer than the version
// the proxy has. The arm's picture of the repository goes only to a proxy that has none.
func (s *server) proxyCopy(w http.ResponseWriter, r *http.Request) {
	var after int64
	if q := r.URL.Query().Get("after"); q != "" {
		n, err := strconv.ParseInt(q, 10, 64)
		if err != nil || n < 0 {
			http.Error(w, "after is a version, a number from 0", http.StatusBadRequest)
			return
		}
		after = n
	}
	c, newer, err := s.deps.Proxies.LoadCopy(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), copyRepo(r), after)
	if err != nil {
		copyError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !newer {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if after > 0 {
		c.Seeded = nil
	}
	writeJSON(w, http.StatusOK, copyWire(c))
}

// proxySaveCopy stores the copy a measured task's proxy sends as the version after the one it read.
func (s *server) proxySaveCopy(w http.ResponseWriter, r *http.Request) {
	var in wire.Copy
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxShadowBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || in.Version < 0 {
		http.Error(w, "the body is not what this route takes", http.StatusBadRequest)
		return
	}
	v, err := s.deps.Proxies.SaveCopy(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), copyRepo(r), in.Version, copyOf(in))
	if err != nil {
		copyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wire.CopyVersion{Version: v})
}

// proxyCopyOpened takes a measured task's proxy's report that it opened its copy of a repository, for the note on the
// task's page.
func (s *server) proxyCopyOpened(w http.ResponseWriter, r *http.Request) {
	var in wire.CopyOpened
	if !decodeProxy(w, r, &in) {
		return
	}
	if in.TookMS < 0 || in.Bytes < 0 {
		http.Error(w, "the time and the size are counts from 0", http.StatusBadRequest)
		return
	}
	o := domain.CopyOpened{Took: time.Duration(in.TookMS) * time.Millisecond, Bytes: in.Bytes}
	if err := s.deps.Proxies.CopyOpened(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), copyRepo(r), o); err != nil {
		copyError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// copyError answers a copy route's failure: 409 with the stored version when it moved past the one read, 422 for a
// save that has less than the stored copy, and 404 for a repository the task's row does not name.
func copyError(w http.ResponseWriter, r *http.Request, err error) {
	var moved *domain.CopyMovedError
	switch {
	case errors.As(err, &moved):
		writeJSON(w, http.StatusConflict, wire.CopyVersion{Version: moved.Stored})
	case errors.Is(err, domain.ErrShadowShrinks):
		http.Error(w, "the save has less than the stored copy", http.StatusUnprocessableEntity)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "the task has no copy of this repository", http.StatusNotFound)
	default:
		proxyError(w, r, err)
	}
}

func copyOf(in wire.Copy) domain.CopySaved {
	c := domain.CopySaved{Made: shadowOf(in.ShadowMade).Made, Bundle: in.Bundle}
	if in.Seeded != nil {
		c.Seeded = &domain.CopySeed{Refs: make(map[string]domain.Commit, len(in.Seeded.Refs)), Newest: in.Seeded.Newest}
		for ref, commit := range in.Seeded.Refs {
			c.Seeded.Refs[ref] = domain.Commit(commit)
		}
	}
	return c
}

func copyWire(c domain.CopySaved) wire.Copy {
	out := wire.Copy{Version: c.Version, ShadowMade: shadowWire(domain.ShadowSaved{Made: c.Made, Bundle: c.Bundle})}
	if c.Seeded != nil {
		out.Seeded = &wire.CopySeed{Refs: make(map[string]string, len(c.Seeded.Refs)), Newest: c.Seeded.Newest}
		for ref, commit := range c.Seeded.Refs {
			out.Seeded.Refs[ref] = string(commit)
		}
	}
	return out
}
