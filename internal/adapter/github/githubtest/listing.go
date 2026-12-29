package githubtest

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type install struct {
	owner     string
	suspended bool
	repos     []string
}

type listFailure struct {
	status  int
	message string
}

// AddInstallation makes the App installed on owner, with the repositories it was given, as full names. A suspended
// installation is listed by GET /app/installations, and its repositories are refused. It returns the installation's id.
func (f *Fake) AddInstallation(owner string, suspended bool, repos ...string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installs = append(f.installs, install{owner: owner, suspended: suspended, repos: repos})
	return int64(len(f.installs))
}

// SetApp names the App the fake serves at GET /app, by its slug and name. Without it the slug is "moor-fake".
func (f *Fake) SetApp(slug, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.appSlug, f.appName = slug, name
}

// FailListing makes every request to list installations or their repositories answer with status and message. A 429,
// or a 403 whose message names the rate limit, also says the rate limit is used up.
func (f *Fake) FailListing(status int, message string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listFailure = &listFailure{status, message}
}

// listRoute serves the installations of the App and, for an installation's token, the repositories it can see, a page
// at a time. It reports whether the request was one of those.
func (f *Fake) listRoute(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	switch r.URL.Path {
	case "/app":
		reply(w, http.StatusOK, map[string]any{"id": 17, "slug": cmp.Or(f.appSlug, "moor-fake"), "name": cmp.Or(f.appName, "Moor Fake")})
	case "/app/installations":
		if !f.failList(w) {
			items, _ := pageHeader(w, r, f.installationItems())
			reply(w, http.StatusOK, items)
		}
	case "/installation/repositories":
		if !f.failList(w) {
			f.repositories(w, r)
		}
	default:
		return false
	}
	return true
}

// failList answers with the failure FailListing set, if any, and reports whether it did.
func (f *Fake) failList(w http.ResponseWriter) bool {
	lf := f.listFailure
	if lf == nil {
		return false
	}
	if lf.status == http.StatusTooManyRequests || (lf.status == http.StatusForbidden && strings.Contains(lf.message, "rate limit")) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	}
	reply(w, lf.status, map[string]string{"message": lf.message})
	return true
}

func (f *Fake) installationItems() []any {
	var items []any
	for i, in := range f.installs {
		item := map[string]any{"id": i + 1, "account": map[string]any{"login": in.owner}}
		if in.suspended {
			item["suspended_at"] = "2026-01-02T03:04:05Z"
		}
		items = append(items, item)
	}
	return items
}

// repositories serves the repositories of the installation whose token made the request.
func (f *Fake) repositories(w http.ResponseWriter, r *http.Request) {
	_, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	id, _ := strconv.Atoi(strings.TrimPrefix(token, "fake-app-token-"))
	if id < 1 || id > len(f.installs) {
		reply(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	in := f.installs[id-1]
	if in.suspended {
		reply(w, http.StatusForbidden, map[string]string{"message": "This installation has been suspended"})
		return
	}
	var items []any
	for _, full := range in.repos {
		owner, name, _ := strings.Cut(full, "/")
		items = append(items, map[string]any{"full_name": full, "name": name, "owner": map[string]any{"login": owner}})
	}
	page, total := pageHeader(w, r, items)
	reply(w, http.StatusOK, map[string]any{"total_count": total, "repositories": page})
}

// pageHeader cuts the page the request asks for out of items, links the next page if there is one, and gives the page
// and how many items there are in all.
func pageHeader(w http.ResponseWriter, r *http.Request, items []any) ([]any, int) {
	page, next := paged(r, items)
	if next != "" {
		w.Header().Set("Link", fmt.Sprintf("<%s>; rel=\"next\"", next))
	}
	return page, len(items)
}

// paged cuts one page out of items as the page and per_page of the request ask, and gives the URL of the next page.
func paged(r *http.Request, items []any) ([]any, string) {
	q := r.URL.Query()
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per < 1 || per > 100 {
		per = 30
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(page, 1)
	lo, hi := min((page-1)*per, len(items)), min(page*per, len(items))
	if hi == len(items) {
		return items[lo:hi], ""
	}
	q.Set("page", strconv.Itoa(page+1))
	q.Set("per_page", strconv.Itoa(per))
	return items[lo:hi], "http://" + r.Host + r.URL.Path + "?" + q.Encode()
}
