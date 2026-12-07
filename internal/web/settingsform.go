package web

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// SettingsForms writes a Settings tab's rows onto the settings document, keeping the keys and comments the tab does
// not show.
type SettingsForms interface {
	General(text, agent string) (string, error)
	Network(text string, f domain.NetworkForm) (string, error)
}

// setRowClass is a row of a Settings tab: the shared row with the line under it that the last row drops.
const setRowClass = rowClass + " border-b border-line last:border-b-0"

// plainLinkClass is a quiet link in a page head, such as Edit as YAML next to Save.
const plainLinkClass = "inline-flex h-control-s items-center text-base text-muted no-underline hover:text-text hover:underline"

// agents are the agents the desk image ships, the choices of the default agent.
var agents = []string{domain.DefaultHarness, "grok"}

// settingsFormView is a Settings tab drawn as rows: a view of the newest version of the settings document.
type settingsFormView struct {
	Tab    string
	Base   int
	Agents []formChoice
	// Tests and Cases say what experiments and held_out hold, which the rows show and the YAML view changes.
	Tests, Cases string
	Branches     []formChoice
	Hosts        []ruleRow
	Conns        []formChoice
	Preset       presetRow
}

// ruleRow is a rule as the Network tab shows it. Fixed is a rule the rows cannot show whole, changed as YAML only.
type ruleRow struct {
	ID, Name, Hosts, Uses, Methods string
	Fixed                          bool
}

// presetRow is preset_hosts as one choice: all, none, or keep for the list the document names.
type presetRow struct {
	Choice, Keep, Words string
}

// methodChoices are the methods a new host may allow, as the form posts them; empty is every method.
var methodChoices = []formChoice{{Value: "GET", Label: "GET"}, {Value: "GET POST", Label: "GET POST"}, {Value: "", Label: "all methods"}}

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
	if tab != "network" {
		return v, "", nil
	}
	chips, err := s.deps.Settings.Secrets(r.Context())
	if err != nil {
		return settingsFormView{}, "", err //nolint:wrapcheck // the service names what it read
	}
	app, hasApp := doc.GitHubApp()
	for _, c := range connectionsOf(chips, app, hasApp) {
		v.Conns = append(v.Conns, formChoice{Value: c.ID, Label: c.Label})
	}
	for i, b := range doc.Protected() {
		v.Branches = append(v.Branches, formChoice{ID: "branch-" + strconv.Itoa(i), Value: string(b), Label: string(b), On: true})
	}
	for i, rule := range doc.Rules {
		v.Hosts = append(v.Hosts, ruleRowOf(i, rule, app.Name))
	}
	v.Preset = presetOf(doc.PresetHosts)
	return v, "", nil
}

func ruleRowOf(i int, rule domain.Rule, appName string) ruleRow {
	hosts := make([]string, len(rule.Hosts))
	for j, h := range rule.Hosts {
		hosts[j] = h.String()
	}
	row := ruleRow{ID: "rule-" + strconv.Itoa(i), Name: rule.Name, Hosts: strings.Join(hosts, ", "), Uses: "No key", Methods: "all methods", Fixed: !rule.IsRow()}
	switch {
	case rule.Credential != "" && rule.Credential == appName:
		row.Uses = "Uses GitHub"
	case rule.Credential != "":
		row.Uses = "Uses " + labelOf(rule.Credential)
	}
	if row.Fixed {
		row.Uses += ". Edit as YAML to change."
	}
	if ms := rule.Allow.Methods(); !rule.Allow.Any && len(ms) > 0 {
		texts := make([]string, len(ms))
		for j, m := range ms {
			texts[j] = string(m)
		}
		row.Methods = strings.Join(texts, " ")
	}
	return row
}

func presetOf(groups []domain.HostGroup) presetRow {
	all := domain.PresetGroups()
	names := func(gs []domain.HostGroup) []string {
		out := make([]string, len(gs))
		for i, g := range gs {
			out[i] = string(g)
		}
		return out
	}
	switch {
	case groups == nil:
		first := names(all[:min(3, len(all))])
		return presetRow{Choice: "all", Words: strings.Join(first, ", ") + " and " + strconv.Itoa(len(all)-len(first)) + " more groups, read with no key."}
	case len(groups) == 0:
		return presetRow{Choice: "none", Words: "None. Tasks reach only the hosts above."}
	}
	return presetRow{Choice: "keep", Keep: strconv.Itoa(len(groups)) + " groups", Words: strings.Join(names(groups), ", ") + ", read with no key."}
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
	text, err := s.tabText(r, cur.Text)
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &invalid):
		refused(w, r, invalid.Problems)
	case err != nil:
		serverError(w, r, err)
	default:
		return text, true
	}
	return "", false
}

// tabText writes the posted tab onto text. A row that does not read comes back as an InvalidSettingsError.
func (s *server) tabText(r *http.Request, text string) (string, error) {
	switch r.PostForm.Get("form") {
	case "general":
		agent, err := domain.ParseHarness(r.PostForm.Get("harness"))
		if err != nil {
			return "", invalidRows([]domain.SettingsProblem{{Message: err.Error()}})
		}
		return s.deps.SettingsForms.General(text, agent) //nolint:wrapcheck // the adapter names the problems
	case "network":
		f, err := s.readNetworkForm(r)
		if err != nil {
			return "", err
		}
		return s.deps.SettingsForms.Network(text, f) //nolint:wrapcheck // the adapter names the problems
	}
	return "", invalidRows([]domain.SettingsProblem{{Message: "The form names no Settings tab."}})
}

func invalidRows(problems []domain.SettingsProblem) error {
	return &domain.InvalidSettingsError{Problems: problems}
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

// readNetworkForm reads the posted Network tab. A rule the rows show whose box was unticked is removed, and a rule they
// cannot show is never named.
func (s *server) readNetworkForm(r *http.Request) (domain.NetworkForm, error) {
	pf := r.PostForm
	branches, problems := readBranches(pf)
	add, hostProblems := readNewHost(pf)
	if problems = append(problems, hostProblems...); len(problems) > 0 {
		return domain.NetworkForm{}, invalidRows(problems)
	}
	f := domain.NetworkForm{Branches: branches, Add: add, Preset: map[string]domain.PresetChoice{"all": domain.PresetAll, "none": domain.PresetNone}[pf.Get("preset")]}
	doc, err := s.deps.Settings.Newest(r.Context())
	if err != nil {
		return f, err //nolint:wrapcheck // the service names what it read
	}
	for _, rule := range doc.Rules {
		if rule.IsRow() && !slices.Contains(pf["rule"], rule.Name) {
			f.Remove = append(f.Remove, rule.Name)
		}
	}
	return f, nil
}

// readBranches reads the ticked branch chips and the one typed to add, never nil, since no branch means none.
func readBranches(pf url.Values) ([]domain.BranchPattern, []domain.SettingsProblem) {
	texts := pf["branch"]
	if extra := strings.TrimSpace(pf.Get("newbranch")); extra != "" {
		texts = append(texts, extra)
	}
	out := []domain.BranchPattern{}
	var problems []domain.SettingsProblem
	for _, text := range texts {
		b, err := domain.ParseBranchPattern(text)
		if err != nil {
			problems = append(problems, domain.SettingsProblem{Message: err.Error()})
		}
		out = append(out, b)
	}
	return out, problems
}

// readNewHost reads the host typed into Add host, nil when none was typed.
func readNewHost(pf url.Values) (*domain.HostRule, []domain.SettingsProblem) {
	text := strings.TrimSpace(pf.Get("newhost"))
	if text == "" {
		return nil, nil
	}
	host, err := domain.ParseHostPort(text)
	if err != nil {
		return nil, []domain.SettingsProblem{{Message: err.Error()}}
	}
	add := &domain.HostRule{Host: host, Credential: pf.Get("newconn")}
	for _, m := range strings.Fields(pf.Get("newmeth")) {
		add.Methods = append(add.Methods, domain.Method(m))
	}
	return add, nil
}
