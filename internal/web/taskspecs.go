package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// TaskSpecService is what the saved task editor needs: one versioned document per saved task, by file.
type TaskSpecService interface {
	Current(ctx context.Context, file string) (domain.SettingsVersion, error)
	// Check parses a document and gives a *domain.InvalidSettingsError for one it refuses.
	Check(text string) (domain.TaskSpec, error)
	// CheckSaved is every check a save of text to file must pass, with a *domain.InvalidSettingsError for a refusal.
	CheckSaved(ctx context.Context, file, text string) error
	Save(ctx context.Context, in domain.TaskSpecSave) (domain.SettingsSaved, error)
	History(ctx context.Context, file string) ([]domain.SettingsEntry, error)
	// SaveAs saves the newest text of a task's own spec as version 1 of the saved task slug.
	SaveAs(ctx context.Context, id domain.TaskID, slug string, by domain.Person) (domain.SettingsVersion, error)
	DiffFrom(ctx context.Context, file string, base int, text string) ([]domain.DiffLine, error)
	VersionText(ctx context.Context, file string, n int) (string, error)
	PermissionsOnly(ctx context.Context, file string, base int, text string) (bool, error)
	HostLines(ctx context.Context, file string, base int, text string) ([]string, error)
	// Own reads a task's own spec, as an Apply of a proposal of it reads it.
	Own(text string) (domain.OwnSpec, error)
}

// SpecHeldOut starts the held-out run of version v of the saved spec in file, as by, the person who saved it, who sees
// with sight.
type SpecHeldOut interface {
	SpecSaved(ctx context.Context, file string, v domain.SettingsVersion, by domain.Person, sight domain.Sight)
}

const (
	taskSpecLive = "Tasks that start from now on use it."
)

func (s *server) taskSpecRoutes(r chi.Router) {
	r.Get("/task-specs", s.savedTasksPage)
	if s.deps.TaskSpecs == nil {
		return
	}
	people := r.With(peopleOnly)
	const api = "/api/task-specs/{slug}"
	r.Get("/task-specs/{slug}", s.taskSpecPage)
	r.Get("/saved/{slug}", s.savedTaskPage)
	r.Get(api, s.getTaskSpec)
	people.Put(api, s.putTaskSpec)
	people.Delete(api, s.deleteTaskSpec)
	if s.deps.SpecForms != nil {
		people.Post("/api/task-specs", s.createTaskSpec)
	}
	r.Post(api+"/check", s.checkTaskSpec)
	r.Get(api+"/versions", s.taskSpecVersions)
	if s.deps.HomeTries != nil {
		r.Post(api+"/try", s.trySpecDraft)
	}
	people.Post("/api/tasks/{id}/save-as", s.saveTaskAs)
	if s.deps.Pauses != nil {
		people.Post(api+"/pause", s.pauseTaskSpec)
		people.Post(api+"/resume", s.resumeTaskSpec)
	}
}

func taskSpecURL(slug string) string { return "/api/task-specs/" + slug }

func taskSpecHist(slug string) histLinks {
	return histLinks{List: taskSpecURL(slug) + "/versions", One: taskSpecURL(slug) + "/versions?n=%d", Saved: "spec-saved"}
}

// taskSpecFile is the file the path's slug names, and answers not found for a slug that names none.
func (s *server) taskSpecFile(w http.ResponseWriter, r *http.Request) (slug, file string, ok bool) {
	slug = chi.URLParam(r, "slug")
	file = domain.SavedSpecDir + slug + ".yaml"
	if domain.ValidSpecFile(file) != nil {
		s.notFound(w, r)
		return slug, file, false
	}
	return slug, file, true
}

func (s *server) taskSpecViewOf(r *http.Request, slug string, cur domain.SettingsVersion) docView {
	v := docView{
		Name: slug, Heading: "Saved task " + slug, Text: cur.Text, Version: cur.N,
		SaveURL: taskSpecURL(slug), Hist: taskSpecHist(slug),
		Links: docLinks{Check: taskSpecURL(slug) + "/check", Schema: "/static/schema/task-spec.schema.json", Label: "Saved task"},
	}
	if _, isService := personOf(r.Context()).Service(); isService {
		v.ReadOnly = msgServiceReadOnly
	}
	v.Reading = s.readingOf(cur.Text)
	return v
}

func (s *server) taskSpecPage(w http.ResponseWriter, r *http.Request) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	cur, err := s.deps.TaskSpecs.Current(r.Context(), file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	v := s.taskSpecViewOf(r, slug, cur)
	entries, err := s.deps.TaskSpecs.History(r.Context(), file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	try, run, menu := specTryView{}, (*specEntry)(nil), repoMenu{}
	if v.ReadOnly == "" {
		try = s.specTryOf(r.Context(), slug, cur)
		run, menu = s.savedRun(r.Context(), cur)
	}
	form, ok := s.formPage(r, slug, cur, &v, entries)
	if ok {
		form.Try = try
		form.Run, form.RunMenu = run, menu
		if cur.N == 0 {
			form.NewName = cleanName(r.URL.Query().Get("name"))
			form.Title = cmp.Or(form.NewName, form.Title)
		}
		form.Watch = s.watchPickFor(r.Context(), domain.SpecScope(domain.SpecName(form.Doc.Name)), form.Doc.Name)
		render(w, r, http.StatusOK, taskSpecForm(s.pageData(r), form))
		return
	}
	v.Heading, v.Blurb = cmp.Or(form.Title, slug), cmp.Or(form.Sub, s.editedLine(r, entries))
	render(w, r, http.StatusOK, taskSpecPage(s.pageData(r), v, try, run, menu, nil, s.savers(r.Context(), entries)))
}

// savedRun is the Run of the saved task at cur and the menu its repository is searched in, or nil when it cannot be started by hand here.
func (s *server) savedRun(ctx context.Context, cur domain.SettingsVersion) (*specEntry, repoMenu) {
	if s.deps.Run == nil || cur.Text == "" {
		return nil, repoMenu{}
	}
	spec, err := s.deps.TaskSpecs.Check(cur.Text)
	if err != nil {
		return nil, repoMenu{}
	}
	run := specEntry{Name: string(spec.Name), Spec: spec}
	return &run, s.repoMenu(ctx).forRun(run)
}

func (s *server) getTaskSpec(w http.ResponseWriter, r *http.Request) {
	_, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	cur, err := s.deps.TaskSpecs.Current(r.Context(), file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": file, "version": cur.N, "text": cur.Text})
}

func (s *server) putTaskSpec(w http.ResponseWriter, r *http.Request) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	in, ok := readSave(w, r)
	if !ok {
		return
	}
	if isFormSave(r) {
		if in.Text, ok = s.formText(w, r, slug, file, in.Base); !ok {
			return
		}
	}
	s.saveTaskSpec(w, r, slug, domain.TaskSpecSave{File: file, SettingsSave: in, Merge: true})
}

// deleteTaskSpec saves a version with no text on the base in ?base=, so a delete is stale like any save. A browser
// is sent to the list of saved tasks.
func (s *server) deleteTaskSpec(w http.ResponseWriter, r *http.Request) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	base, err := strconv.Atoi(r.URL.Query().Get("base"))
	if err != nil || base < 0 {
		refusal(w, r, http.StatusBadRequest, "base is the version you started from, a number from 0.")
		return
	}
	in := domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Base: base, Note: "deleted", By: personOf(r.Context())}}
	if !s.newSlugOK(w, r, slug, file) {
		return
	}
	saved, ok := s.saveSpec(w, r, in)
	if !ok {
		return
	}
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", "/task-specs")
		w.WriteHeader(http.StatusOK)
		return
	}
	s.savedTaskSpec(w, r, slug, saved)
}

// newSlugOK refuses a slug with no row that is not a name Save as would accept, so the editor makes no saved task
// that save as could not have. A slug that already has a row keeps working whatever its shape.
func (s *server) newSlugOK(w http.ResponseWriter, r *http.Request, slug, file string) bool {
	if _, err := domain.SavedSpecFile(slug); err == nil {
		return true
	}
	cur, err := s.deps.TaskSpecs.Current(r.Context(), file)
	if err != nil {
		serverError(w, r, err)
		return false
	}
	if cur.N > 0 {
		return true
	}
	refusal(w, r, http.StatusUnprocessableEntity, msgBadSlug)
	return false
}

func (s *server) saveTaskSpec(w http.ResponseWriter, r *http.Request, slug string, in domain.TaskSpecSave) {
	if !s.newSlugOK(w, r, slug, in.File) {
		return
	}
	if saved, ok := s.saveSpec(w, r, in); ok {
		s.savedTaskSpec(w, r, slug, saved)
	}
}

// saveSpec saves in and starts its held-out run, or answers why it was not saved and gives false.
func (s *server) saveSpec(w http.ResponseWriter, r *http.Request, in domain.TaskSpecSave) (domain.SettingsSaved, bool) {
	saved, err := s.deps.TaskSpecs.Save(r.Context(), in)
	var invalid *domain.InvalidSettingsError
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &invalid):
		refused(w, r, invalid.Problems)
	case errors.As(err, &stale):
		s.staleTaskSpec(w, r, in.File)
	case err != nil:
		serverError(w, r, err)
	default:
		if !saved.Unchanged && s.deps.HeldOut != nil {
			s.deps.HeldOut.SpecSaved(r.Context(), in.File, saved.Version, in.By, sightOf(r.Context()))
		}
		return saved, true
	}
	return saved, false
}

// staleTaskSpec answers 409 with the newest version and its text, which a script needs to merge into.
func (s *server) staleTaskSpec(w http.ResponseWriter, r *http.Request, file string) {
	cur, err := s.deps.TaskSpecs.Current(r.Context(), file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		staleSave(w, r, cur.N)
		return
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": "Not saved. Someone saved v" + strconv.Itoa(cur.N) + " while you were editing.", "newest": cur.N, "version": cur.N, "text": cur.Text,
	})
}

// savedSpecJSON is a task spec save's JSON answer, with the version a save merged onto when its base was older.
func savedSpecJSON(saved domain.SettingsSaved) map[string]any {
	out := map[string]any{"version": saved.Version.N, "unchanged": saved.Unchanged}
	if saved.MergedOnto > 0 {
		out["merged_onto"] = saved.MergedOnto
	}
	return out
}

func savedSpecText(saved domain.SettingsSaved) string {
	if saved.MergedOnto > 0 {
		return "Saved as v" + strconv.Itoa(saved.Version.N) + ". v" + strconv.Itoa(saved.MergedOnto) + "'s changes are kept. " + taskSpecLive
	}
	return "Saved v" + strconv.Itoa(saved.Version.N) + ". " + taskSpecLive
}

func (s *server) savedTaskSpec(w http.ResponseWriter, r *http.Request, slug string, saved domain.SettingsSaved) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, savedSpecJSON(saved))
		return
	}
	if saved.Unchanged {
		w.Header().Set("HX-Reswap", "none")
		render(w, r, http.StatusOK, toastResponse(toastInfo, "No changes to save."))
		return
	}
	w.Header().Set("HX-Trigger", "spec-saved")
	msg := savedSpecText(saved)
	if isFormSave(r) {
		w.Header().Set("HX-Reswap", "none")
		render(w, r, http.StatusOK, specFormSaved(saved.Version.N, msg))
		return
	}
	render(w, r, http.StatusOK, specSaved(saved.Version.Text, saved.Version.N, msg, s.taskSpecViewOf(r, slug, saved.Version)))
}

func (s *server) checkTaskSpec(w http.ResponseWriter, r *http.Request) {
	_, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	in, ok := readSave(w, r)
	if !ok {
		return
	}
	var problems []domain.SettingsProblem
	var invalid *domain.InvalidSettingsError
	if err := s.deps.TaskSpecs.CheckSaved(r.Context(), file, in.Text); errors.As(err, &invalid) {
		problems = invalid.Problems
	} else if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		render(w, r, http.StatusOK, errsList(problems, false))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"errors": problemsJSON(problems)})
}

// taskSpecVersions lists the versions, newest first, each a diff on the one before. With ?n= and a browser it answers
// that version's diff alone.
func (s *server) taskSpecVersions(w http.ResponseWriter, r *http.Request) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	entries, err := s.deps.TaskSpecs.History(r.Context(), file)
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
		render(w, r, http.StatusOK, historyAt(taskSpecHist(slug), entries, who, 0, false))
		return
	}
	for _, e := range entries {
		if e.N == n {
			render(w, r, http.StatusOK, repoSpecDiffResponse(e, entries, who, taskSpecHist(slug)))
			return
		}
	}
	http.NotFound(w, r)
}
