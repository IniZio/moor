package web

import (
	"cmp"
	"context"
	"encoding/json"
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
}

func (s *server) specTryOf(ctx context.Context, slug string, cur domain.SettingsVersion) specTryView {
	if s.deps.HomeTries == nil || cur.Text == "" {
		return specTryView{}
	}
	v := specTryView{URL: taskSpecURL(slug) + "/try", Repos: s.repoMenu(ctx).Repos}
	if spec, err := s.deps.TaskSpecs.Check(cur.Text); err == nil {
		v.PullRequest, v.Repos = spec.On.PullRequest != nil, runRepos(spec, v.Repos)
	}
	return v
}

// trySpecDraft starts a Try of the editor's unsaved text against the saved task's live version, on one case.
func (s *server) trySpecDraft(w http.ResponseWriter, r *http.Request) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	text, input, ok := readSpecTry(w, r)
	if !ok {
		return
	}
	if isFormSave(r) {
		base, _ := strconv.Atoi(r.PostForm.Get("base"))
		if text, ok = s.formText(w, r, slug, file, base); !ok {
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
	s.startTryOf(w, r, domain.TryStart{Spec: string(live.Name), Cases: []string{input}, Change: domain.SpecVersions{Text: text}, N: 1})
}

// readSpecTry reads the draft and the case from a JSON body or from the form htmx sends.
func readSpecTry(w http.ResponseWriter, r *http.Request) (text, input string, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in struct{ Text, Input string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "the body is not the JSON of a draft Try: text, input", http.StatusBadRequest)
			return "", "", false
		}
		return in.Text, in.Input, true
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return "", "", false
	}
	return r.PostForm.Get("text"), r.PostForm.Get("input"), true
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

// armsHead fills the compare page's line of what the arms differ in, and for a spec Try the change it tries.
func (s *server) armsHead(ctx context.Context, t domain.HomeTry, v *compareView) {
	v.Kind, v.Cand, v.Base = armLabels(t.Change)
	if c, ok := t.Change.(domain.SpecVersions); ok {
		v.Diff = s.specDiff(ctx, t, c)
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
func (s *server) specDiff(ctx context.Context, t domain.HomeTry, c domain.SpecVersions) []domain.DiffLine {
	if s.deps.TaskSpecs == nil || len(t.Tasks) == 0 {
		return nil
	}
	first, err := s.deps.Tasks.Load(ctx, t.Tasks[0].Task)
	if err != nil || first.Spec == nil {
		return nil
	}
	text := c.Text
	if text == "" {
		if text, err = s.deps.TaskSpecs.VersionText(ctx, first.Spec.File, c.Version); err != nil {
			return nil
		}
	}
	diff, err := s.deps.TaskSpecs.DiffFrom(ctx, first.Spec.File, c.Base, text)
	if err != nil {
		return nil
	}
	return diff
}
