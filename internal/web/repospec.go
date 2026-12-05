package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// RepoSpecService is what the repository spec editor needs: one versioned document per repository.
type RepoSpecService interface {
	Current(ctx context.Context, repo domain.Repo) (domain.SettingsVersion, error)
	Check(ctx context.Context, text string) ([]domain.SettingsProblem, error)
	Save(ctx context.Context, in domain.RepoSpecSave) (domain.SettingsSaved, error)
	History(ctx context.Context, repo domain.Repo) ([]domain.SettingsEntry, error)
	// AllowBlocked saves a version of the spec of the task's repository that allows the blocked request.
	AllowBlocked(ctx context.Context, task domain.TaskID, id domain.BlockedID, by domain.Person) (domain.RepoSpecAllow, error)
	// Secrets is the state of each secrets block of the newest version, with no value.
	Secrets(ctx context.Context, repo domain.Repo) ([]domain.RepoSecretChip, error)
	// SetSecret stores the value of a secrets block, and RemoveSecret drops it; each saves a version noting who.
	SetSecret(ctx context.Context, in domain.RepoSecretSet) (domain.SettingsVersion, error)
	RemoveSecret(ctx context.Context, in domain.RepoSecretSet) (domain.SettingsVersion, error)
	// DiffFrom is the change from version base of the repository's spec to text.
	DiffFrom(ctx context.Context, repo domain.Repo, base int, text string) ([]domain.DiffLine, error)
}

// repoSecretsView is the chips of a spec's secrets blocks. URL is the route of the list, and of each block under it.
type repoSecretsView struct {
	URL      string
	Chips    []domain.RepoSecretChip
	ReadOnly bool
}

func (v repoSecretsView) chipURL(name string) string { return v.URL + "/" + url.PathEscape(name) }

type jsonRepoSecret struct {
	Name     string     `json:"name"`
	Stored   bool       `json:"stored"`
	StoredAt *time.Time `json:"stored_at,omitempty"`
}

func repoSecretsJSON(chips []domain.RepoSecretChip) []jsonRepoSecret {
	out := make([]jsonRepoSecret, len(chips))
	for i, c := range chips {
		out[i] = jsonRepoSecret{Name: c.Name, Stored: c.Stored()}
		if c.Stored() {
			at := c.StoredAt
			out[i].StoredAt = &at
		}
	}
	return out
}

type docView struct {
	Name, Heading, Back, BackText, Blurb, Text string
	Version                                    int
	SaveURL                                    string
	Links                                      docLinks
	Hist                                       histLinks
	// ReadOnly says why the person may not save, and is empty when they may.
	ReadOnly string
}

const repoSpecBlurb = "Hosts, names, setup and secrets this repository's tasks need beyond the org settings. It only adds."

func (s *server) repoSpecRoutes(r chi.Router) {
	if s.deps.RepoSpecs == nil {
		return
	}
	people := r.With(peopleOnly)
	const api = "/api/repositories/{host}/{owner}/{name}/spec"
	r.Get("/repositories/{host}/{owner}/{name}/spec", s.repoSpecPage)
	r.Get(api, s.getRepoSpec)
	people.Put(api, s.putRepoSpec)
	r.Post(api+"/check", s.checkRepoSpec)
	r.Get(api+"/versions", s.repoSpecVersions)
	r.Get(api+"/secrets", s.repoSecrets)
	people.Put(api+"/secrets/{secret}", s.putRepoSecret)
	people.Delete(api+"/secrets/{secret}", s.deleteRepoSecret)
}

func specURL(repo domain.Repo) string { return "/api/repositories/" + repoPath(repo) + "/spec" }

func specHist(repo domain.Repo) histLinks {
	return histLinks{List: specURL(repo) + "/versions", One: specURL(repo) + "/versions?n=%d", Saved: "spec-saved"}
}

// seenSpecRepo is the repository the path names when the person sees it, and answers not found when they do not.
func (s *server) seenSpecRepo(w http.ResponseWriter, r *http.Request) (domain.Repo, bool) {
	repo := repoOf(r)
	if !sightOf(r.Context()).Sees(repo) {
		s.notFound(w, r)
		return repo, false
	}
	return repo, true
}

// pushedSpecRepo is seenSpecRepo, and answers 403 with why when the person cannot push to it. Editing a spec takes
// push on its repository.
func (s *server) pushedSpecRepo(w http.ResponseWriter, r *http.Request) (domain.Repo, bool) {
	repo, ok := s.seenSpecRepo(w, r)
	if !ok {
		return repo, false
	}
	if why := sightOf(r.Context()).Refusal(repo); why != "" {
		refusal(w, r, http.StatusForbidden, why)
		return repo, false
	}
	return repo, true
}

func (s *server) repoSpecViewOf(r *http.Request, repo domain.Repo, cur domain.SettingsVersion) docView {
	v := docView{
		Name: string(repo.Path), Heading: "Repository spec", Back: "/repositories/" + repoPath(repo), BackText: string(repo.Path), Blurb: repoSpecBlurb, Text: cur.Text, Version: cur.N,
		SaveURL: specURL(repo), Hist: specHist(repo), ReadOnly: sightOf(r.Context()).Refusal(repo),
		Links: docLinks{Check: specURL(repo) + "/check", Schema: "/static/schema/repo-spec.schema.json", Label: "Repository spec"},
	}
	if _, isService := personOf(r.Context()).Service(); isService {
		v.ReadOnly = "A service token reads a spec and cannot save it. Sign in as yourself to save."
	}
	return v
}

func (s *server) repoSpecPage(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.seenSpecRepo(w, r)
	if !ok {
		return
	}
	cur, err := s.deps.RepoSpecs.Current(r.Context(), repo)
	if err != nil {
		serverError(w, r, err)
		return
	}
	v := s.repoSpecViewOf(r, repo, cur)
	secrets, err := s.secretsView(r, repo, v.ReadOnly != "")
	if err != nil {
		serverError(w, r, err)
		return
	}
	entries, open := s.openedSpecVersion(r, repo)
	render(w, r, http.StatusOK, repoSpecPage(s.pageData(r), v, secrets, entries, open, s.savers(r.Context(), entries)))
}

func (s *server) secretsView(r *http.Request, repo domain.Repo, readOnly bool) (repoSecretsView, error) {
	chips, err := s.deps.RepoSpecs.Secrets(r.Context(), repo)
	if err != nil {
		return repoSecretsView{}, err //nolint:wrapcheck // the service names the repository
	}
	return repoSecretsView{URL: specURL(repo) + "/secrets", Chips: chips, ReadOnly: readOnly}, nil
}

// repoSecrets answers the chips of the newest version's secrets blocks: a browser gets them drawn, as after a save.
func (s *server) repoSecrets(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.seenSpecRepo(w, r)
	if !ok {
		return
	}
	v, err := s.secretsView(r, repo, s.repoSpecViewOf(r, repo, domain.SettingsVersion{}).ReadOnly != "")
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		render(w, r, http.StatusOK, repoSecretChips(v))
		return
	}
	writeJSON(w, http.StatusOK, repoSecretsJSON(v.Chips))
}

// putRepoSecret stores the value a person typed on a secret's chip. The value goes to the service and never back.
func (s *server) putRepoSecret(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return
	}
	value := r.PostForm.Get("value")
	if value == "" {
		refusal(w, r, http.StatusBadRequest, "Type the value to store.")
		return
	}
	in := domain.RepoSecretSet{Repo: repo, Name: chi.URLParam(r, "secret"), Value: value, By: personOf(r.Context())}
	v, err := s.deps.RepoSpecs.SetSecret(r.Context(), in)
	s.wroteSecret(w, r, in, v, err, "Stored the value of "+in.Name+". Tasks get it at their next request.")
}

func (s *server) deleteRepoSecret(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	in := domain.RepoSecretSet{Repo: repo, Name: chi.URLParam(r, "secret"), By: personOf(r.Context())}
	v, err := s.deps.RepoSpecs.RemoveSecret(r.Context(), in)
	s.wroteSecret(w, r, in, v, err, "Removed the value of "+in.Name+". Tasks stop getting it at their next request.")
}

func (s *server) wroteSecret(w http.ResponseWriter, r *http.Request, in domain.RepoSecretSet, v domain.SettingsVersion, err error, msg string) {
	var stale *domain.StaleSettingsError
	switch {
	case errors.Is(err, domain.ErrNotFound):
		refusal(w, r, http.StatusNotFound, "The spec of "+string(in.Repo.Path)+" has no secret "+in.Name+" with that state. Reload the page.")
		return
	case errors.As(err, &stale):
		staleSave(w, r, stale.Newest)
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, map[string]any{"version": v.N})
		return
	}
	view, err := s.secretsView(r, in.Repo, false)
	if err != nil {
		serverError(w, r, err)
		return
	}
	w.Header().Set("HX-Trigger", "spec-saved")
	render(w, r, http.StatusOK, repoSecretsSaved(view, msg))
}

// openedSpecVersion reads the version a link asks History to open with, as ?version=N, with the history beside it. A
// version that is not there leaves History closed.
func (s *server) openedSpecVersion(r *http.Request, repo domain.Repo) ([]domain.SettingsEntry, *domain.SettingsEntry) {
	n, err := strconv.Atoi(r.URL.Query().Get("version"))
	if err != nil {
		return nil, nil
	}
	entries, err := s.deps.RepoSpecs.History(r.Context(), repo)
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

func (s *server) getRepoSpec(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.seenSpecRepo(w, r)
	if !ok {
		return
	}
	cur, err := s.deps.RepoSpecs.Current(r.Context(), repo)
	if err != nil {
		serverError(w, r, err)
		return
	}
	chips, err := s.deps.RepoSpecs.Secrets(r.Context(), repo)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo.Key(), "version": cur.N, "text": cur.Text, "secrets": repoSecretsJSON(chips)})
}

func (s *server) putRepoSpec(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	in, ok := readSave(w, r)
	if !ok {
		return
	}
	saved, err := s.deps.RepoSpecs.Save(r.Context(), domain.RepoSpecSave{Repo: repo, SettingsSave: in})
	var invalid *domain.InvalidSettingsError
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &invalid):
		refused(w, r, invalid.Problems)
	case errors.As(err, &stale):
		staleSave(w, r, stale.Newest)
	case err != nil:
		serverError(w, r, err)
	default:
		s.savedSpec(w, r, repo, saved)
	}
}

func (s *server) savedSpec(w http.ResponseWriter, r *http.Request, repo domain.Repo, saved domain.SettingsSaved) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, map[string]any{"version": saved.Version.N, "unchanged": saved.Unchanged})
		return
	}
	if saved.Unchanged {
		w.Header().Set("HX-Reswap", "none")
		render(w, r, http.StatusOK, toastResponse("No changes to save."))
		return
	}
	w.Header().Set("HX-Trigger", "spec-saved")
	msg := "Saved v" + strconv.Itoa(saved.Version.N) + ". It applies to tasks that start from now on."
	render(w, r, http.StatusOK, specSaved(saved.Version.Text, saved.Version.N, msg, s.repoSpecViewOf(r, repo, saved.Version)))
}

func (s *server) checkRepoSpec(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.seenSpecRepo(w, r); !ok {
		return
	}
	in, ok := readSave(w, r)
	if !ok {
		return
	}
	problems, err := s.deps.RepoSpecs.Check(r.Context(), in.Text)
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		render(w, r, http.StatusOK, errsList(problems, false))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"errors": problemsJSON(problems)})
}

// repoSpecVersions lists the versions, newest first, each a diff on the one before. With ?n= and a browser it answers
// that version's diff alone.
func (s *server) repoSpecVersions(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.seenSpecRepo(w, r)
	if !ok {
		return
	}
	entries, err := s.deps.RepoSpecs.History(r.Context(), repo)
	if err != nil {
		serverError(w, r, err)
		return
	}
	who := s.savers(r.Context(), entries)
	if !isHTMX(r) {
		out := make([]jsonVersion, len(entries))
		for i, e := range entries {
			out[i] = versionJSON(e, who)
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if err != nil {
		render(w, r, http.StatusOK, historyAt(specHist(repo), entries, who, 0, false))
		return
	}
	for _, e := range entries {
		if e.N == n {
			render(w, r, http.StatusOK, repoSpecDiffResponse(e, entries, who, specHist(repo)))
			return
		}
	}
	http.NotFound(w, r)
}
