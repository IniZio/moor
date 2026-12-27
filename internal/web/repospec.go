package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// RepoSpecService is what the repository spec editor needs: one versioned document per repository.
type RepoSpecService interface {
	Current(ctx context.Context, settings domain.SettingsRepo) (domain.SettingsVersion, error)
	Check(ctx context.Context, text string) ([]domain.SettingsProblem, error)
	Save(ctx context.Context, in domain.RepoSpecSave) (domain.SettingsSaved, error)
	History(ctx context.Context, settings domain.SettingsRepo) ([]domain.SettingsEntry, error)
	// AllowBlocked saves one version of the spec of the requests' repository that allows them all.
	AllowBlocked(ctx context.Context, ids []domain.BlockedID, by domain.Person) (domain.RepoSpecAllow, error)
	// OrgRules is the name of the org rule that covers a host and port, empty when none does: a request it covers
	// cannot be allowed for a repository.
	OrgRules(ctx context.Context) (func(host string, port int) string, error)
	// Remove drops every version of the repository's spec and its stored secret values, and gives domain.ErrNotFound
	// when it has no spec.
	Remove(ctx context.Context, repo domain.Repo) error
	// Secrets is the state of each secrets block of the newest version, with no value.
	Secrets(ctx context.Context, settings domain.SettingsRepo) ([]domain.SecretChip, error)
	// SetSecret stores the value of a repository's secret, and RemoveSecret drops it. Neither saves a version.
	SetSecret(ctx context.Context, in domain.RepoSecretSet) error
	RemoveSecret(ctx context.Context, in domain.RepoSecretSet) error
	// DiffFrom is the change from version base of the repository's spec to text.
	DiffFrom(ctx context.Context, settings domain.SettingsRepo, base int, text string) ([]domain.DiffLine, error)
}

type docView struct {
	Name, Heading, Back, BackText, Blurb, Text string
	Version                                    int
	SaveURL                                    string
	Links                                      docLinks
	Hist                                       histLinks
	// ReadOnly says why the person may not save, and is empty when they may.
	ReadOnly string
	// Form links the saved task form, and Note says why the form cannot show the document.
	Form, Note string
	// Reading is the saved task read back in plain words beside its editor, nil for a document that has none.
	Reading *specReading
}

const repoSpecBlurb = "Extra hosts, keys and the setup command for tasks on this repository. It adds to Settings and removes nothing."

func (s *server) repoSpecRoutes(r chi.Router) {
	if s.deps.RepoSpecs == nil {
		return
	}
	people := r.With(peopleOnly)
	const api = "/api/repositories/{host}/{owner}/{name}/spec"
	r.Get("/repositories/{host}/{owner}/{name}/spec", s.repoSpecPage)
	r.Get("/repositories/{host}/{owner}/{name}/keys", s.repoKeysPage)
	r.Get(api, s.getRepoSpec)
	people.Put(api, s.putRepoSpec)
	r.Post(api+"/check", s.checkRepoSpec)
	r.Get(api+"/versions", s.repoSpecVersions)
	r.Get(api+"/secrets", s.repoSecrets)
	people.Post(api+"/secrets", s.newRepoSecret)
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
		Name: string(repo.Path), Heading: "Repository settings", Back: "/repositories/" + repoPath(repo), BackText: string(repo.Path), Blurb: repoSpecBlurb, Text: cur.Text, Version: cur.N,
		SaveURL: specURL(repo), Hist: specHist(repo), ReadOnly: sightOf(r.Context()).Refusal(repo),
		Links: docLinks{Check: specURL(repo) + "/check", Schema: "/static/schema/repo-spec.schema.json", Label: "Repository settings"},
	}
	if _, isService := personOf(r.Context()).Service(); isService {
		v.ReadOnly = msgServiceReadOnly
	}
	return v
}

// repoSpecPage is the Settings tab of one repository: its settings document in the editor.
func (s *server) repoSpecPage(w http.ResponseWriter, r *http.Request) {
	info, ok := s.repositoryInfo(w, r)
	if !ok {
		return
	}
	cur, err := s.deps.RepoSpecs.Current(r.Context(), domain.RepoSettings(info.Repo))
	if err != nil {
		serverError(w, r, err)
		return
	}
	head, err := s.repoHeadOf(r, info, "settings")
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, repoSpecPage(s.settingsPageData(r), head, s.repoSpecViewOf(r, info.Repo, cur), s.docLead(r.Context(), cur)))
}

// repoKeysPage is the Keys tab of one repository: the keys its settings name and those stored.
func (s *server) repoKeysPage(w http.ResponseWriter, r *http.Request) {
	info, ok := s.repositoryInfo(w, r)
	if !ok {
		return
	}
	head, err := s.repoHeadOf(r, info, "keys")
	if err != nil {
		serverError(w, r, err)
		return
	}
	v, err := s.repoKeysViewOf(r, domain.RepoSettings(info.Repo))
	if err != nil {
		serverError(w, r, err)
		return
	}
	_, v.Adding = r.URL.Query()["add"]
	v.Adding = v.Adding && v.canEdit()
	render(w, r, http.StatusOK, repoKeysPage(s.settingsPageData(r), head, v))
}

// repoKeysViewOf is a repository's keys as Connections rows, in the order its settings name them, then the others stored.
func (s *server) repoKeysViewOf(r *http.Request, sr domain.SettingsRepo) (connectionsView, error) {
	repo, _ := sr.Repo()
	base, err := s.secretsView(r, sr, s.repoSpecViewOf(r, repo, domain.SettingsVersion{}).ReadOnly != "")
	if err != nil {
		return connectionsView{}, err
	}
	base.ID = "repo-keys"
	v := connectionsView{secretsView: base, Page: "/repositories/" + repoPath(repo) + "/keys", now: s.now()}
	for _, c := range base.Chips {
		v.Keys = append(v.Keys, keyRowOf(c))
	}
	return v, nil
}

func (s *server) secretsView(r *http.Request, sr domain.SettingsRepo, readOnly bool) (secretsView, error) {
	repo, _ := sr.Repo()
	chips, err := s.deps.RepoSpecs.Secrets(r.Context(), sr)
	if err != nil {
		return secretsView{}, err //nolint:wrapcheck // the service names the repository
	}
	v := secretsView{ID: "spec-secrets", URL: specURL(repo) + "/secrets", Saved: "spec-saved", Scope: repo.Key(), Chips: chips, ReadOnly: readOnly}
	return s.withNames(r, v), nil
}

// repoSecrets answers the chips of the newest version's secrets blocks: a browser gets them drawn, as after a save.
func (s *server) repoSecrets(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.seenSpecRepo(w, r)
	if !ok {
		return
	}
	v, err := s.secretsView(r, domain.RepoSettings(repo), s.repoSpecViewOf(r, repo, domain.SettingsVersion{}).ReadOnly != "")
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		render(w, r, http.StatusOK, secretChips(v))
		return
	}
	writeJSON(w, http.StatusOK, v.json())
}

// putRepoSecret stores the value a person typed on a secret's chip. The value goes to the service and never back.
func (s *server) putRepoSecret(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	value, ok := readSecretValue(w, r)
	if !ok {
		return
	}
	in := domain.RepoSecretSet{Repo: repo, Name: chi.URLParam(r, "secret"), Value: value, By: personOf(r.Context())}
	err := s.deps.RepoSpecs.SetSecret(r.Context(), in)
	s.wroteSecret(w, r, in, err, "Stored the value of "+in.Name+". Tasks use it from now on.")
}

// newRepoSecret stores the value of a key the person names on the Keys tab's add row.
func (s *server) newRepoSecret(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	value, ok := readSecretValue(w, r)
	if !ok {
		return
	}
	in := domain.RepoSecretSet{Repo: repo, Name: strings.TrimSpace(r.PostForm.Get("name")), Value: value, By: personOf(r.Context())}
	err := s.deps.RepoSpecs.SetSecret(r.Context(), in)
	s.wroteSecret(w, r, in, err, "Stored the value of "+in.Name+". Tasks use it from now on.")
}

func (s *server) deleteRepoSecret(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.pushedSpecRepo(w, r)
	if !ok {
		return
	}
	in := domain.RepoSecretSet{Repo: repo, Name: chi.URLParam(r, "secret"), By: personOf(r.Context())}
	err := s.deps.RepoSpecs.RemoveSecret(r.Context(), in)
	s.wroteSecret(w, r, in, err, "Removed the value of "+in.Name+". Tasks stop using it now.")
}

func (s *server) wroteSecret(w http.ResponseWriter, r *http.Request, in domain.RepoSecretSet, err error, msg string) {
	if !secretWritten(w, r, in.Name, repoSecretForm, err) {
		return
	}
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, map[string]any{"name": in.Name, "set": in.Value != ""})
		return
	}
	view, err := s.repoKeysViewOf(r, domain.RepoSettings(in.Repo))
	if err != nil {
		serverError(w, r, err)
		return
	}
	head := repoHead{Row: repoRowView{Href: "/repositories/" + repoPath(in.Repo)}, Tab: "keys", Keys: len(view.Keys)}
	render(w, r, http.StatusOK, repoKeysSaved(head, view, msg))
}

func (s *server) getRepoSpec(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.seenSpecRepo(w, r)
	if !ok {
		return
	}
	cur, err := s.deps.RepoSpecs.Current(r.Context(), domain.RepoSettings(repo))
	if err != nil {
		serverError(w, r, err)
		return
	}
	secrets, err := s.secretsView(r, domain.RepoSettings(repo), true)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo.Key(), "version": cur.N, "text": cur.Text, "secrets": secrets.json()})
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
		render(w, r, http.StatusOK, toastResponse(toastInfo, "No changes to save."))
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
	entries, err := s.deps.RepoSpecs.History(r.Context(), domain.RepoSettings(repo))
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
