package web

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// specTryView is the saved task editor's Try: where it posts and the repositories it offers, or with PullRequest a
// link to paste. Empty hides it.
type specTryView struct {
	URL         string
	PullRequest bool
	Repos       []domain.Repo
	// Inputs are the inputs the saved task declares, which the Try's fields give to both arms.
	Inputs []domain.Input
}

// tryInclude is the fields a Try posts: those of include, and the inputs' when the saved task declares any.
func tryInclude(include string, v specTryView) string {
	if len(v.Inputs) == 0 {
		return include
	}
	return include + ", #" + tryInputs.ID
}

func (s *server) specTryOf(ctx context.Context, slug string, cur domain.SettingsVersion) specTryView {
	if s.deps.HomeTries == nil || cur.Text == "" {
		return specTryView{}
	}
	v := specTryView{URL: taskSpecURL(slug) + "/try", Repos: s.repoMenu(ctx).Repos}
	if spec, err := s.deps.TaskSpecs.Check(cur.Text); err == nil {
		v.PullRequest, v.Repos, v.Inputs = spec.On.PullRequest != nil, runRepos(spec, v.Repos), spec.DispatchInputs()
	}
	return v
}

// trySpecDraft starts a Try of the editor's unsaved text against the saved task's live version, on one case.
func (s *server) trySpecDraft(w http.ResponseWriter, r *http.Request) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	try, ok := readSpecTry(w, r)
	if !ok {
		return
	}
	if isFormSave(r) {
		base, _ := strconv.Atoi(r.PostForm.Get("base"))
		if try.Text, ok = s.formText(w, r, slug, file, base); !ok {
			return
		}
	}
	cur, err := s.deps.TaskSpecs.Current(r.Context(), file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	live, err := s.deps.TaskSpecs.Check(cur.Text)
	if cur.Text == "" || err != nil {
		refusal(w, r, http.StatusUnprocessableEntity, "The Try cannot start: "+slug+" has no live version to try against.")
		return
	}
	s.startTryOf(w, r, domain.TryStart{Spec: string(live.Name), Cases: []string{try.Input}, Change: domain.SpecVersions{Text: try.Text}, N: 1, Inputs: try.Inputs})
}

// specTry is what a draft Try is read from: the draft, the case and the inputs given to both arms.
type specTry struct {
	Text, Input string
	Inputs      map[string]string
}

// readSpecTry reads the draft, the case and the inputs from a JSON body or from the form htmx sends.
func readSpecTry(w http.ResponseWriter, r *http.Request) (specTry, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in specTry
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "the body is not the JSON of a draft Try: text, input, and inputs as an object of text values", http.StatusBadRequest)
			return specTry{}, false
		}
		return in, true
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return specTry{}, false
	}
	return specTry{Text: r.PostForm.Get("text"), Input: r.PostForm.Get("input"), Inputs: formInputs(r.PostForm)}, true
}

func problemLines(problems []domain.SettingsProblem) string {
	parts := make([]string, len(problems))
	for i, p := range problems {
		parts[i] = p.Message
		if p.Line > 0 {
			parts[i] = "line " + strconv.Itoa(p.Line) + ": " + p.Message
		}
	}
	return strings.Join(parts, "; ")
}

// changeJSON is what the Try's arms differ in, as its JSON names it.
func changeJSON(c domain.TryChange) map[string]any {
	if v, ok := c.(domain.SpecVersions); ok {
		return map[string]any{"kind": "spec", "spec_text": v.Text, "spec_version": v.Version, "base_version": v.Base}
	}
	h, _ := c.(domain.HomeRefs)
	return map[string]any{"kind": "home", "home_ref": h.Ref, "base_ref": h.BaseRef}
}

// armsHead fills the compare page's line of what the arms differ in, and for a spec Try the change it tries and, for
// a draft, the version it may be or was saved as.
func (s *server) armsHead(ctx context.Context, t domain.HomeTry, v *compareView) {
	v.Kind, v.Cand, v.Base = armLabels(t.Change)
	c, ok := t.Change.(domain.SpecVersions)
	file := s.tryFile(ctx, t)
	if !ok || file == "" {
		return
	}
	v.Diff = s.specDiff(ctx, file, c)
	if c.Text == "" {
		return
	}
	hist, err := s.deps.TaskSpecs.History(ctx, file)
	if err != nil || len(hist) == 0 {
		return
	}
	for _, e := range hist {
		if strings.HasPrefix(e.Note, tryNotePrefix(t.ID)) {
			v.SavedAs = e.N
			return
		}
	}
	if _, isService := personOf(ctx).Service(); !isService {
		v.SaveAs = hist[0].N + 1
	}
}

func tryNotePrefix(id domain.TryID) string { return fmt.Sprintf("from Try #%d,", id) }

// tryFile is the file of the saved task a spec Try ran, empty when it cannot be read.
func (s *server) tryFile(ctx context.Context, t domain.HomeTry) string {
	if s.deps.TaskSpecs == nil || len(t.Tasks) == 0 {
		return ""
	}
	first, err := s.deps.Tasks.Load(ctx, t.Tasks[0].Task)
	if err != nil || first.Spec == nil {
		return ""
	}
	return first.Spec.File
}

// saveTryDraft saves a spec Try's draft as the next version of its saved task on the Try's baseline, as the editor
// saves: a baseline that is no longer the newest version is merged onto it when the changes are apart, else stale.
func (s *server) saveTryDraft(w http.ResponseWriter, r *http.Request) {
	t, _, ok := s.loadTry(w, r)
	if !ok {
		return
	}
	c, _ := t.Change.(domain.SpecVersions)
	file := s.tryFile(r.Context(), t)
	if c.Text == "" || file == "" {
		refusal(w, r, http.StatusUnprocessableEntity, fmt.Sprintf("Try #%d has no draft to save.", t.ID))
		return
	}
	note := fmt.Sprintf("%s started by %s", tryNotePrefix(t.ID), t.By)
	saved, ok := s.saveSpec(w, r, domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Base: c.Base, Text: c.Text, Note: note, By: personOf(r.Context())}, Merge: true})
	switch {
	case !ok:
	case !isHTMX(r):
		writeJSON(w, http.StatusOK, savedSpecJSON(saved))
	case saved.Unchanged:
		w.Header().Set("HX-Reswap", "none")
		render(w, r, http.StatusOK, toastResponse(toastInfo, "No changes to save."))
	default:
		w.Header().Set("HX-Reswap", "none")
		render(w, r, http.StatusOK, trySavedResponse(savedSpecText(saved), strconv.FormatInt(int64(t.ID), 10), saved.Version.N))
	}
}

// armLabels names what a Try's arms differ in: its kind, home or spec, and the candidate and the baseline.
func armLabels(c domain.TryChange) (kind, cand, base string) {
	v, ok := c.(domain.SpecVersions)
	if !ok {
		h, _ := c.(domain.HomeRefs)
		return "home", h.Ref, cmp.Or(h.BaseRef, "the newest home")
	}
	cand = "draft"
	if v.Text == "" {
		cand = "v" + strconv.Itoa(v.Version)
	}
	return "spec", cand, "v" + strconv.Itoa(v.Base)
}

// specDiff is the candidate's text over the baseline's, nil when it cannot be read.
func (s *server) specDiff(ctx context.Context, file string, c domain.SpecVersions) []domain.DiffLine {
	text := c.Text
	if text == "" {
		var err error
		if text, err = s.deps.TaskSpecs.VersionText(ctx, file, c.Version); err != nil {
			return nil
		}
	}
	diff, err := s.deps.TaskSpecs.DiffFrom(ctx, file, c.Base, text)
	if err != nil {
		return nil
	}
	return diff
}
