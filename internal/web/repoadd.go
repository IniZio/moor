package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// AppInfo is what the portal knows of its GitHub App as GitHub shows it.
type AppInfo interface {
	// Slug is the App's public name, the last part of github.com/apps/<slug>, and empty while it cannot be read.
	Slug(ctx context.Context) string
}

func (s *server) appSlug(ctx context.Context) string {
	if s.deps.App == nil {
		return ""
	}
	return s.deps.App.Slug(ctx)
}

// installURL is the page where the App is installed on more repositories, empty with no slug.
func installURL(slug string) string {
	if slug == "" {
		return ""
	}
	return "https://github.com/apps/" + slug + "/installations/new"
}

// newRepoSpec is the first version of a repository's settings. Saving it is what adds the repository to the list.
func newRepoSpec(repo domain.Repo) string { return "# Settings for " + string(repo.Path) + "\n" }

// repoMembershipRoutes adds a repository to the list, removes it, and lists those that can be added. The two writes
// take what saving the repository's spec takes: a person, with push on the repository.
func (s *server) repoMembershipRoutes(r chi.Router) {
	if s.deps.RepoSpecs == nil {
		return
	}
	people := r.With(peopleOnly)
	const one = "/api/repositories/{host}/{owner}/{name}"
	people.Post(one, s.addRepository)
	people.Delete(one, s.removeRepository)
}

type jsonAddable struct {
	Repository string `json:"repository"`
	Host       string `json:"host"`
	Path       string `json:"path"`
}

// addableRepositories lists the repositories the App reaches that the person may add: they push to them, and the list
// does not show them yet.
func (s *server) addableRepositories(w http.ResponseWriter, r *http.Request) {
	all, err := s.seenRepositories(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	counts, err := s.taskCounts(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	sight := sightOf(r.Context())
	out := []jsonAddable{}
	for _, info := range all {
		if info.Allowed && !info.HasFolder && counts.of(info.Repo).Total == 0 && sight.Refusal(info.Repo) == "" {
			out = append(out, jsonAddable{Repository: repoPath(info.Repo), Host: string(info.Repo.Host), Path: string(info.Repo.Path)})
		}
	}
	slug := s.appSlug(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"repositories": out, "app": slug, "install_url": installURL(slug), "note": s.repoMenuOf(r.Context()).Note})
}

// addRepository makes the repository's settings document, which lists the repository. It is not a refusal when the
// repository is listed already, and it answers 409 for one the App does not reach.
func (s *server) addRepository(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	info, err := s.deps.Repositories.Repository(r.Context(), repo)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		serverError(w, r, err)
		return
	}
	if !info.HasFolder {
		if !info.Allowed {
			refusal(w, r, http.StatusConflict, strings.TrimSpace(notAllowed(repo.Path)+" "+s.repoMenuOf(r.Context()).Note))
			return
		}
		_, err := s.deps.RepoSpecs.Save(r.Context(), domain.RepoSpecSave{Repo: repo, SettingsSave: domain.SettingsSave{Text: newRepoSpec(repo), Note: "Added to moor", By: personOf(r.Context())}})
		var stale *domain.StaleSettingsError
		if err != nil && !errors.As(err, &stale) {
			serverError(w, r, fmt.Errorf("add %s: %w", repo, err))
			return
		}
	}
	s.membershipReply(w, r, repo, map[string]any{"repository": repoPath(repo), "added": !info.HasFolder}, "Added "+string(repo.Path)+".")
}

// removeRepository drops the repository's settings document and its secret values. Its tasks stay. It is refused while
// a task of the repository is live, which a removal would leave without the settings it started with.
func (s *server) removeRepository(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	counts, err := s.taskCounts(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	if n := counts.of(repo).Live; n > 0 {
		refusal(w, r, http.StatusConflict, fmt.Sprintf("%s has %s live. Stop or wait for them to end, then remove it.", repo.Path, plural(n, "task")))
		return
	}
	switch err := s.deps.RepoSpecs.Remove(r.Context(), repo); {
	case errors.Is(err, domain.ErrNotFound):
		refusal(w, r, http.StatusConflict, string(repo.Path)+" has no settings of its own in moor to remove. It is listed because of its tasks or its folder in the team's home.")
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	s.membershipReply(w, r, repo, map[string]any{"repository": repoPath(repo), "removed": true, "tasks": counts.of(repo).Total}, "Removed "+string(repo.Path)+" from moor.")
}

func (s *server) membershipReply(w http.ResponseWriter, r *http.Request, repo domain.Repo, body map[string]any, msg string) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, body)
		return
	}
	w.Header().Set("HX-Reswap", "none")
	w.Header().Set("HX-Trigger", repositoriesChanged)
	render(w, r, http.StatusOK, toastResponse(msg))
}
