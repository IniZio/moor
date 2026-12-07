package web

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// SettingsForms writes a Settings tab's rows onto the settings document, keeping the keys and comments the tab does
// not show.
type SettingsForms interface {
	General(text, agent string) (string, error)
}

// agents are the agents the desk image ships, the choices of the default agent.
var agents = []string{domain.DefaultHarness, "grok"}

// settingsFormView is a Settings tab drawn as rows: a view of the newest version of the settings document.
type settingsFormView struct {
	Tab    string
	Base   int
	Agents []formChoice
	// Tests and Cases say what experiments and held_out hold, which the rows show and the YAML view changes.
	Tests, Cases string
}

const msgFormCannotRead = "The form cannot read this document: fix the problems under the editor."

// settingsFormOf is tab as rows of the version cur, or why the rows cannot show it.
func (s *server) settingsFormOf(r *http.Request, tab string, cur domain.SettingsVersion) (settingsFormView, string, error) {
	if len(s.deps.Settings.Check(cur.Text)) > 0 {
		return settingsFormView{}, msgFormCannotRead, nil
	}
	doc, err := s.deps.Settings.Newest(r.Context())
	if err != nil {
		return settingsFormView{}, "", err //nolint:wrapcheck // the service names what it read
	}
	v := settingsFormView{Tab: tab, Base: cur.N, Tests: testsText(doc.Experiments), Cases: casesText(doc.HeldOut)}
	agent := cmp.Or(doc.Harness, domain.DefaultHarness)
	choices := agents
	if !slices.Contains(choices, agent) {
		choices = append(slices.Clone(agents), agent)
	}
	for _, a := range choices {
		v.Agents = append(v.Agents, formChoice{Value: a, Label: a, On: a == agent})
	}
	return v, "", nil
}

func testsText(exps []domain.Experiment) string {
	if len(exps) == 0 {
		return "None running. Each new task runs one arm, picked by weight."
	}
	parts := make([]string, len(exps))
	for i, e := range exps {
		arms := make([]string, len(e.Arms))
		for j, a := range e.Arms {
			arms[j] = a.Value + " " + strconv.Itoa(a.Weight)
		}
		parts[i] = e.Name + ": " + strings.Join(arms, ", ")
	}
	return strings.Join(parts, "; ") + ". Each new task runs one arm, picked by weight."
}

func casesText(h domain.HeldOut) string {
	var parts []string
	switch n := len(h.Cases); {
	case n == 1:
		parts = append(parts, "1 fixed case: "+h.Cases[0].Spec+" on "+h.Cases[0].Input)
	case n > 1:
		parts = append(parts, strconv.Itoa(n)+" fixed cases")
	}
	if h.Recent != nil && *h.Recent > 0 {
		parts = append(parts, "the "+strconv.Itoa(*h.Recent)+" most recent tasks")
	}
	if len(parts) == 0 {
		return "None."
	}
	return strings.Join(parts, ", and ") + "."
}

// settingsTab draws tab as rows, or the YAML view when it was asked for, when this portal has no form, or when the
// rows cannot read the document.
func (s *server) settingsTab(w http.ResponseWriter, r *http.Request, tab string) {
	cur, err := s.deps.Settings.Current(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	q := r.URL.Query()
	why := ""
	if s.deps.SettingsForms != nil && q.Get("view") != "yaml" && !q.Has("version") {
		v, note, err := s.settingsFormOf(r, tab, cur)
		if err != nil {
			serverError(w, r, err)
			return
		}
		if note == "" {
			render(w, r, http.StatusOK, settingsForm(s.pageData(r), v))
			return
		}
		why = note
	}
	entries, open := s.historyAt(r)
	back := s.deps.SettingsForms != nil && why == ""
	render(w, r, http.StatusOK, settingsPage(s.pageData(r), cur, entries, open, s.savers(r.Context(), entries), why, back))
}

// settingsFormText is the newest version's text with the posted tab written onto it. It answers the request itself
// and gives false when it cannot.
func (s *server) settingsFormText(w http.ResponseWriter, r *http.Request, base int) (string, bool) {
	if s.deps.SettingsForms == nil {
		refusal(w, r, http.StatusBadRequest, "This portal saves Settings as YAML only.")
		return "", false
	}
	cur, err := s.deps.Settings.Current(r.Context())
	if err != nil {
		serverError(w, r, err)
		return "", false
	}
	if cur.N != base {
		staleSave(w, r, cur.N)
		return "", false
	}
	var text string
	switch r.PostForm.Get("form") {
	case "general":
		agent, perr := domain.ParseHarness(r.PostForm.Get("harness"))
		if perr != nil {
			refused(w, r, []domain.SettingsProblem{{Message: perr.Error()}})
			return "", false
		}
		text, err = s.deps.SettingsForms.General(cur.Text, agent)
	default:
		refusal(w, r, http.StatusBadRequest, "form names no Settings tab.")
		return "", false
	}
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &invalid):
		refused(w, r, invalid.Problems)
	case err != nil:
		refused(w, r, []domain.SettingsProblem{{Message: err.Error()}})
	default:
		return text, true
	}
	return "", false
}

// formSaved draws the saved tab again from the new version, with the save's message.
func (s *server) formSaved(w http.ResponseWriter, r *http.Request, saved domain.SettingsSaved) {
	v, _, err := s.settingsFormOf(r, r.PostForm.Get("form"), saved.Version)
	if err != nil {
		serverError(w, r, err)
		return
	}
	w.Header().Set("HX-Trigger", "settings-saved")
	render(w, r, http.StatusOK, settingsFormSaved(v, savedMessage(saved)))
}
